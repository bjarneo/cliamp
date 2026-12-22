package browser

import "os/exec"

// detach does nothing, because a Windows program with a window stays open when
// the console of its parent closes.
func detach(*exec.Cmd) {}
