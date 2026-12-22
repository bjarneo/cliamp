package main

import "os"

// leadsTerminal reports false on Windows, where cliamp does not register the
// handler of cliamp:// links.
func leadsTerminal() bool { return false }

// readerGone reports nothing on Windows. A closed reader shows there only when
// cliamp writes to the pipe.
func readerGone(*os.File) bool { return false }
