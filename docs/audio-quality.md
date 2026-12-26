# Audio Quality

Set the output sample rate, speaker buffer size, resample quality, and bit depth in `~/.config/cliamp/config.toml`.

## Configuration

Add these settings to your config file as needed:

```toml
# Output sample rate in Hz: 0 (auto), 22050, 44100, 48000, 96000, 192000
sample_rate = 0

# Speaker buffer in milliseconds (50-5000)
buffer_ms = 250

# Resample quality (1-4, where 4 is best)
resample_quality = 4

# Sample size of the audio that FFmpeg decodes: 16 (default) or 32 (lossless)
bit_depth = 16
```

All settings are optional. The defaults are shown above.

## What they do

| Setting            | Effect                                                                 |
|--------------------|------------------------------------------------------------------------|
| `sample_rate`      | Output rate sent to the sound card. 0 reads the rate of the default output device on macOS and uses 44100 on other platforms. 48000 matches most modern DACs. |
| `buffer_ms`        | Lower values reduce latency. Higher values reduce glitches. The default is 250. Try 500 if audio pops, or 2000 for unstable radio streams. |
| `resample_quality` | Sinc interpolation quality when a file rate differs from the output rate. 4 gives the best quality; 1 is fastest. |
| `bit_depth`        | Sample size of the audio that FFmpeg decodes. 32 uses float samples and keeps all bits of 24-bit audio. FFmpeg decodes m4a, mp4, aac, alac, opus, wma, webm, wv, mka and mkv files, flac, wav and ogg files with more than 2 channels, and each finite track from a web server or a provider. Local mp3, flac, wav and ogg files with 1 or 2 channels always play at full precision, and this setting does not change them. |

cliamp sends 32-bit float samples to the audio device for each value of `bit_depth`. It mixes files with more than 2 channels to stereo.

An EQ band above 0 dB or a volume above 0 dB can push loud music over the full
scale of the audio device. cliamp then lowers the level until the peaks fit. The
level rises again over the next seconds. Quiet music keeps its full boost.

## Quick recipes

**Lossless / high-resolution setup** (good DAC, high CPU capacity):

```toml
sample_rate = 96000
buffer_ms = 250
resample_quality = 4
bit_depth = 32
```

**Low-latency / low-capacity hardware**:

```toml
sample_rate = 44100
buffer_ms = 200
resample_quality = 1
```

**Unstable radio connection**:

```toml
buffer_ms = 2000
```

This can add up to two seconds of playback latency. It gives the audio device more time to handle short network interruptions.

cliamp also decodes up to 4 seconds of a live stream and up to 2 seconds of a
file ahead, and at least 2 times `buffer_ms`. If the network or the disk does
not answer, cliamp outputs silence, and all keys and commands still work. It
waits for a short refill before it resumes. This avoids rapid sound breaks. A
source that stays slower than its audio bitrate can still have silent gaps.
cliamp cannot reconstruct missing audio.

A track ends where cliamp reads the end of its file. When another program still
writes the file, keep the playback more than 2 seconds behind it.

Changes take effect when you next start cliamp.
