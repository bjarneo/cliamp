// Package ipc serves the cliamp remote control protocol over a Unix socket.
//
// The protocol is version 3. Each frame is one JSON object on one line. A
// client sends a Request and the server sends one Response for it. A client
// can send more requests before the responses arrive. A connection that
// subscribes to topics also gets Event frames between the responses.
package ipc

import (
	"encoding/json"
	"fmt"
)

// ProtocolVersion is the version that every request and response carries.
const ProtocolVersion = 3

// Request is one call from a client. ID is kept as raw JSON, so the server
// sends back a string, a number or null with its type unchanged. Async makes
// the server answer at once with the job of the call. Without it the server
// answers when the call ends.
type Request struct {
	Version int             `json:"version"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
	Async   bool            `json:"async,omitempty"`
}

// MarshalJSON always writes the protocol version.
func (r Request) MarshalJSON() ([]byte, error) {
	type request Request
	r.Version = ProtocolVersion
	return json.Marshal(request(r))
}

// Response answers one Request. OK tells which one of Result and Error is
// set.
type Response struct {
	Version int             `json:"version"`
	ID      json.RawMessage `json:"id,omitempty"`
	OK      bool            `json:"ok"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// MarshalJSON always writes the protocol version.
func (r Response) MarshalJSON() ([]byte, error) {
	type response Response
	r.Version = ProtocolVersion
	return json.Marshal(response(r))
}

// Error codes are stable protocol values. Clients branch on the code. The
// message is for people and can change.
const (
	// CodeInvalidVersion: the request has no version, or a version that is
	// not 3.
	CodeInvalidVersion = "invalid_version"
	// CodeInvalidRequest: the frame is not a valid request object.
	CodeInvalidRequest = "invalid_request"
	// CodeUnknownMethod: the server has no method with this name.
	CodeUnknownMethod = "unknown_method"
	// CodeInvalidParams: the parameters do not match the method.
	CodeInvalidParams = "invalid_params"
	// CodeNotFound: the named provider, playlist, theme, device or job does
	// not exist.
	CodeNotFound = "not_found"
	// CodeUnsupported: the provider cannot do this operation.
	CodeUnsupported = "unsupported"
	// CodeConflict: the current state does not allow the call, or the
	// queue changed after the revision that the call names.
	CodeConflict = "conflict"
	// CodeUnavailable: this runtime does not serve the method, or it is busy
	// or shutting down.
	CodeUnavailable = "unavailable"
	// CodeCanceled: a client or a shutdown canceled the call.
	CodeCanceled = "canceled"
	// CodeFailed: the call ran and failed for an external reason, such as
	// a network error.
	CodeFailed = "failed"
	// CodeInternal: an unexpected error in cliamp.
	CodeInternal = "internal_error"
)

// Error is a machine-readable protocol error. Data holds optional details
// in a form that depends on the code.
type Error struct {
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// Error implements error. It returns the message, which is written for people.
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// Errorf returns an Error with code and a formatted message.
func Errorf(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// AsError returns err as an *Error. Any other error becomes CodeFailed with
// the text of err, and nil stays nil.
func AsError(err error) *Error {
	if err == nil {
		return nil
	}
	if e, ok := err.(*Error); ok {
		return e
	}
	return &Error{Code: CodeFailed, Message: err.Error()}
}

func (e *Error) clone() *Error {
	if e == nil {
		return nil
	}
	clone := *e
	clone.Data = cloneRaw(e.Data)
	return &clone
}

func cloneRaw(data json.RawMessage) json.RawMessage {
	if data == nil {
		return nil
	}
	return append(json.RawMessage(nil), data...)
}
