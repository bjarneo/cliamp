//go:build darwin

package spotify

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework CoreAudio -framework Foundation

#import <Foundation/Foundation.h>
#import <CoreAudio/CoreAudio.h>
#import <CoreAudio/AudioHardwareTapping.h>
#import <CoreAudio/CATapDescription.h>
#include <crt_externs.h>
#include <dlfcn.h>
#include <errno.h>
#include <libproc.h>
#include <spawn.h>
#include <stdatomic.h>
#include <stdlib.h>
#include <unistd.h>

// The tap helper is its own TCC client (see cliampSpawnDisclaimed), so macOS
// reads the usage text of the permission prompt from the Info.plist of the
// cliamp binary. LSUIElement keeps cliamp out of the Dock.
__attribute__((used, section("__TEXT,__info_plist")))
static const char cliampInfoPlist[] =
	"<?xml version=\"1.0\" encoding=\"UTF-8\"?>"
	"<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">"
	"<plist version=\"1.0\"><dict>"
	"<key>CFBundleIdentifier</key><string>stream.cliamp</string>"
	"<key>CFBundleName</key><string>cliamp</string>"
	"<key>LSUIElement</key><true/>"
	"<key>NSAudioCaptureUsageDescription</key>"
	"<string>cliamp sends Spotify Soloist audio through its equalizer and visualizers.</string>"
	"</dict></plist>";

extern int responsibility_spawnattrs_setdisclaim(posix_spawnattr_t *attrs, int disclaim);

// cliampSpawnDisclaimed starts path as a process that is its own responsible
// process. TCC then asks for the permission of cliamp, not of the terminal,
// which has no audio capture usage text and gets a refusal without a prompt.
static int cliampSpawnDisclaimed(const char *path, char *const argv[], int inFd, int outFd, int errFd, pid_t *pid) {
	posix_spawnattr_t attr;
	posix_spawn_file_actions_t fa;
	int rc = posix_spawnattr_init(&attr);
	if (rc != 0) return rc;
	rc = posix_spawn_file_actions_init(&fa);
	if (rc != 0) {
		posix_spawnattr_destroy(&attr);
		return rc;
	}
	// CLOEXEC_DEFAULT closes each descriptor that the file actions do not name.
	rc = posix_spawnattr_setflags(&attr, POSIX_SPAWN_CLOEXEC_DEFAULT);
	if (rc == 0) rc = responsibility_spawnattrs_setdisclaim(&attr, 1);
	if (rc == 0) rc = posix_spawn_file_actions_adddup2(&fa, inFd, 0);
	if (rc == 0) rc = posix_spawn_file_actions_adddup2(&fa, outFd, 1);
	if (rc == 0) rc = posix_spawn_file_actions_adddup2(&fa, errFd, 2);
	if (rc == 0) rc = posix_spawn(pid, path, &fa, &attr, argv, *_NSGetEnviron());
	posix_spawn_file_actions_destroy(&fa);
	posix_spawnattr_destroy(&attr);
	return rc;
}

// cliampTapIsSibling reports whether process pid has the same parent as this
// helper. The helper holds the System Audio Recording permission of cliamp,
// so it must not tap a process that another program names.
static int cliampTapIsSibling(pid_t pid) {
	struct proc_bsdinfo info;
	if (proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &info, sizeof(info)) != (int)sizeof(info)) return 0;
	return info.pbi_ppid == (uint32_t)getppid();
}

enum { cliampTapAuthorized = 0, cliampTapDenied = 1, cliampTapUnknown = 2, cliampTapUnsupported = 3 };

// cliampTapAccess reads the System Audio Recording permission of this
// process, and asks for it first when request is set. Core Audio has no
// public call for either, and a tap without the permission gives silence.
static int cliampTapAccess(bool request) {
	if (@available(macOS 14.2, *)) {
		void *tcc = dlopen("/System/Library/PrivateFrameworks/TCC.framework/Versions/A/TCC", RTLD_NOW);
		if (tcc == NULL) return cliampTapUnsupported;
		int (*preflight)(CFStringRef, CFDictionaryRef) = dlsym(tcc, "TCCAccessPreflight");
		void (*ask)(CFStringRef, CFDictionaryRef, void (^)(Boolean)) = dlsym(tcc, "TCCAccessRequest");
		if (preflight == NULL || ask == NULL) return cliampTapUnsupported;
		CFStringRef service = CFSTR("kTCCServiceAudioCapture");
		int state = preflight(service, NULL);
		if (state == cliampTapUnknown && request) {
			dispatch_semaphore_t done = dispatch_semaphore_create(0);
			ask(service, NULL, ^(Boolean granted) {
				dispatch_semaphore_signal(done);
			});
			dispatch_semaphore_wait(done, DISPATCH_TIME_FOREVER);
			state = preflight(service, NULL);
		}
		if (state < cliampTapAuthorized || state > cliampTapUnknown) return cliampTapUnknown;
		return state;
	}
	return cliampTapUnsupported;
}

static AudioObjectID cliampTapID = kAudioObjectUnknown;
static AudioObjectID cliampTapDevice = kAudioObjectUnknown;
static AudioDeviceIOProcID cliampTapProc = NULL;
static _Atomic int cliampTapBroken = 0;

static void cliampTapClose(void) {
	if (@available(macOS 14.2, *)) {
		if (cliampTapDevice != kAudioObjectUnknown) {
			if (cliampTapProc != NULL) {
				AudioDeviceStop(cliampTapDevice, cliampTapProc);
				AudioDeviceDestroyIOProcID(cliampTapDevice, cliampTapProc);
				cliampTapProc = NULL;
			}
			AudioHardwareDestroyAggregateDevice(cliampTapDevice);
			cliampTapDevice = kAudioObjectUnknown;
		}
		if (cliampTapID != kAudioObjectUnknown) {
			AudioHardwareDestroyProcessTap(cliampTapID);
			cliampTapID = kAudioObjectUnknown;
		}
	}
}

// cliampTapFormat reads the stream format of the open tap.
static OSStatus cliampTapFormat(AudioStreamBasicDescription *fmt) {
	AudioObjectPropertyAddress addr = {
		kAudioTapPropertyFormat,
		kAudioObjectPropertyScopeGlobal,
		kAudioObjectPropertyElementMain,
	};
	UInt32 size = sizeof(*fmt);
	return AudioObjectGetPropertyData(cliampTapID, &addr, 0, NULL, &size, fmt);
}

// cliampTapRate returns the sample rate of the open tap, or 0.
static int cliampTapRate(void) {
	AudioStreamBasicDescription fmt = {0};
	if (cliampTapID == kAudioObjectUnknown || cliampTapFormat(&fmt) != noErr) return 0;
	return (int)fmt.mSampleRate;
}

static int cliampTapIsBroken(void) { return atomic_load(&cliampTapBroken); }

// The IO thread belongs to the private aggregate device of this helper, so a
// write that waits on a full pipe delays only the helper.
static void cliampTapWrite(const char *buf, size_t n) {
	while (n > 0) {
		ssize_t w = write(STDOUT_FILENO, buf, n);
		if (w < 0) {
			if (errno == EINTR) continue;
			atomic_store(&cliampTapBroken, 1);
			return;
		}
		buf += w;
		n -= (size_t)w;
	}
}

static int cliampTapFail(const char *step, OSStatus status, char *errBuf, int errLen) {
	snprintf(errBuf, (size_t)errLen, "%s (OSStatus %d)", step, (int)status);
	cliampTapClose();
	return -1;
}

// cliampTapOpen taps the audio of process pid and writes it to stdout as
// interleaved stereo float32. While the tap is read, macOS mutes the direct
// output of the process. It returns the sample rate, 0 when the process has
// no Core Audio client yet, or -1 with a message in errBuf.
static int cliampTapOpen(pid_t pid, char *errBuf, int errLen) {
	if (@available(macOS 14.2, *)) {
		AudioObjectPropertyAddress addr = {
			kAudioHardwarePropertyTranslatePIDToProcessObject,
			kAudioObjectPropertyScopeGlobal,
			kAudioObjectPropertyElementMain,
		};
		AudioObjectID process = kAudioObjectUnknown;
		UInt32 size = sizeof(process);
		OSStatus status = AudioObjectGetPropertyData(kAudioObjectSystemObject, &addr, sizeof(pid), &pid, &size, &process);
		if (status != noErr) return cliampTapFail("find the Soloist audio process", status, errBuf, errLen);
		if (process == kAudioObjectUnknown) return 0;

		CATapDescription *desc = [[CATapDescription alloc] initStereoMixdownOfProcesses:@[ @(process) ]];
		desc.name = @"cliamp-soloist";
		desc.UUID = [NSUUID UUID];
		desc.privateTap = YES;
		desc.muteBehavior = CATapMutedWhenTapped;
		status = AudioHardwareCreateProcessTap(desc, &cliampTapID);
		if (status != noErr) {
			cliampTapID = kAudioObjectUnknown;
			return cliampTapFail("create the process tap", status, errBuf, errLen);
		}

		AudioStreamBasicDescription fmt = {0};
		status = cliampTapFormat(&fmt);
		if (status != noErr) return cliampTapFail("read the tap format", status, errBuf, errLen);
		if (fmt.mFormatID != kAudioFormatLinearPCM || !(fmt.mFormatFlags & kAudioFormatFlagIsFloat) ||
			(fmt.mFormatFlags & kAudioFormatFlagIsNonInterleaved) || fmt.mBitsPerChannel != 32 ||
			fmt.mChannelsPerFrame != 2 || fmt.mSampleRate < 8000) {
			return cliampTapFail("unsupported tap format", 0, errBuf, errLen);
		}

		NSDictionary *aggregate = @{
			@kAudioAggregateDeviceNameKey : @"cliamp-soloist",
			@kAudioAggregateDeviceUIDKey : [[NSUUID UUID] UUIDString],
			@kAudioAggregateDeviceIsPrivateKey : @YES,
			@kAudioAggregateDeviceIsStackedKey : @NO,
			@kAudioAggregateDeviceTapListKey : @[ @{
				@kAudioSubTapUIDKey : desc.UUID.UUIDString,
				@kAudioSubTapDriftCompensationKey : @YES,
			} ],
		};
		status = AudioHardwareCreateAggregateDevice((__bridge CFDictionaryRef)aggregate, &cliampTapDevice);
		if (status != noErr) {
			cliampTapDevice = kAudioObjectUnknown;
			return cliampTapFail("create the capture device", status, errBuf, errLen);
		}

		status = AudioDeviceCreateIOProcIDWithBlock(&cliampTapProc, cliampTapDevice, NULL,
			^(const AudioTimeStamp *now, const AudioBufferList *in, const AudioTimeStamp *inTime,
			  AudioBufferList *out, const AudioTimeStamp *outTime) {
				if (in == NULL || in->mNumberBuffers != 1 || atomic_load(&cliampTapBroken)) return;
				const AudioBuffer *buf = &in->mBuffers[0];
				if (buf->mData == NULL || buf->mNumberChannels != 2) return;
				cliampTapWrite(buf->mData, buf->mDataByteSize - buf->mDataByteSize % 8);
			});
		if (status != noErr) {
			cliampTapProc = NULL;
			return cliampTapFail("create the capture callback", status, errBuf, errLen);
		}
		status = AudioDeviceStart(cliampTapDevice, cliampTapProc);
		if (status != noErr) return cliampTapFail("start the capture device", status, errBuf, errLen);
		return (int)fmt.mSampleRate;
	}
	snprintf(errBuf, (size_t)errLen, "macOS 14.2 or later is required");
	return -1;
}
*/
import "C"

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
	"unsafe"
)

// The tap helper gets one argument: soloistTapArgCheck, soloistTapArgRequest,
// or the pid of the Soloist process to tap.
const (
	soloistTapArgCheck   = "check"
	soloistTapArgRequest = "request"
)

// soloistTapReadyPrefix starts the stderr line that reports the sample rate
// of the tap. Each other stderr line of the helper is an error message. The
// PCM goes to stdout.
const soloistTapReadyPrefix = "ready "

// The helper looks for the Core Audio client of Soloist at the fast interval
// for the first soloistTapFastPolls, which covers the start of Soloist.
const (
	soloistTapFastPoll  = 20 * time.Millisecond
	soloistTapSlowPoll  = 250 * time.Millisecond
	soloistTapFastPolls = 100
)

const (
	soloistTapAuthorized  = int(C.cliampTapAuthorized)
	soloistTapDenied      = int(C.cliampTapDenied)
	soloistTapUnknown     = int(C.cliampTapUnknown)
	soloistTapUnsupported = int(C.cliampTapUnsupported)
)

// soloistTapCommand holds the arguments that run RunSoloistTap in this
// executable. While it is empty, cliamp has no PCM capture.
var soloistTapCommand []string

// SetSoloistTapCommand sets the arguments that make this executable run
// RunSoloistTap. The capture starts the executable again with them.
func SetSoloistTapCommand(args ...string) {
	soloistTapCommand = args
}

// soloistTapExe replaces this executable as the tap helper in tests.
var soloistTapExe string

// spawnSoloistTap starts this executable as the tap helper with args. The
// helper is its own responsible process, so the permission that it reads and
// requests is the permission of cliamp.
func spawnSoloistTap(args []string, stdin, stdout, stderr *os.File) (*os.Process, error) {
	exe := soloistTapExe
	if exe == "" {
		var err error
		if exe, err = os.Executable(); err != nil {
			return nil, fmt.Errorf("locate cliamp: %w", err)
		}
	}
	argv := append(append([]string{exe}, soloistTapCommand...), args...)
	cargv := make([]*C.char, len(argv)+1)
	for i, a := range argv {
		cargv[i] = C.CString(a)
		defer C.free(unsafe.Pointer(cargv[i]))
	}
	var pid C.pid_t
	rc := C.cliampSpawnDisclaimed(cargv[0], &cargv[0], C.int(stdin.Fd()), C.int(stdout.Fd()), C.int(stderr.Fd()), &pid)
	if rc != 0 {
		return nil, fmt.Errorf("start the tap helper: %w", syscall.Errno(rc))
	}
	return os.FindProcess(int(pid))
}

// RunSoloistTap is the body of the hidden `cliamp spotify soloist tap`
// command. With soloistTapArgCheck or soloistTapArgRequest it writes the
// System Audio Recording permission to stdout as one number. The request
// lets macOS ask the user first when the user has not decided. With a pid it
// taps the audio of that Soloist process and writes raw stereo float32 PCM
// to stdout until stdin closes or the process exits.
func RunSoloistTap(args []string) error {
	if len(args) != 1 {
		return errors.New("cliamp starts the tap itself")
	}
	switch args[0] {
	case soloistTapArgCheck, soloistTapArgRequest:
		fmt.Println(int(C.cliampTapAccess(C.bool(args[0] == soloistTapArgRequest))))
		return nil
	}
	pid, err := strconv.Atoi(args[0])
	if err != nil || pid <= 0 {
		return errors.New("cliamp starts the tap itself")
	}
	return runSoloistTap(pid)
}

func runSoloistTap(pid int) error {
	// A closed stdout must end the helper through cliampTapIsBroken, so that
	// it removes the tap, and not through SIGPIPE.
	signal.Ignore(syscall.SIGPIPE)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	parentGone := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		close(parentGone)
	}()

	if C.cliampTapIsSibling(C.pid_t(pid)) == 0 {
		return errors.New("the tap reads only a Soloist process that the same cliamp started")
	}
	if int(C.cliampTapAccess(true)) != soloistTapAuthorized {
		return errors.New("the System Audio Recording permission is not granted to cliamp")
	}

	var errBuf [256]C.char
	rate, polls := 0, 0
	tick := time.NewTicker(soloistTapFastPoll)
	defer tick.Stop()
	defer C.cliampTapClose()
	for {
		if rate == 0 {
			// Soloist gets its Core Audio client when it opens the output.
			switch n := int(C.cliampTapOpen(C.pid_t(pid), &errBuf[0], C.int(len(errBuf)))); {
			case n < 0:
				return errors.New(C.GoString(&errBuf[0]))
			case n > 0:
				rate = n
				fmt.Fprintf(os.Stderr, "%s%d\n", soloistTapReadyPrefix, rate)
				tick.Reset(soloistTapSlowPoll)
			default:
				if polls++; polls == soloistTapFastPolls {
					tick.Reset(soloistTapSlowPoll)
				}
			}
		} else if now := int(C.cliampTapRate()); now != rate {
			// The parent starts a new helper, which reports the new rate.
			return fmt.Errorf("the output sample rate changed from %d Hz to %d Hz", rate, now)
		}
		if C.cliampTapIsBroken() != 0 {
			return nil
		}
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return nil
		}
		select {
		case <-stop:
			return nil
		case <-parentGone:
			return nil
		case <-tick.C:
		}
	}
}
