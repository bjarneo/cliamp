package main

import "os"

// readerGone reports nothing on Windows. A closed reader shows there only when
// cliamp writes to the pipe.
func readerGone(*os.File) bool { return false }
