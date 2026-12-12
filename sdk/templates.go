// Package sdk supplies self-contained guest project templates.
package sdk

import _ "embed"

//go:embed go/plugin_wasip1.go
var Go []byte

//go:embed rust/src/lib.rs
var Rust []byte

//go:embed rust/Cargo.toml
var Cargo []byte
