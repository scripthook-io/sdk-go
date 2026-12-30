// SPDX-License-Identifier: MIT

// Package sdk is the optional ScriptHook helper for Go functions.
//
// A ScriptHook function is a plain UNIX filter: stdin is the input, stdout is
// the output, stderr is the logs. This package is thin sugar over
// os.Stdin, os.Stdout and os.Stderr: you can ignore it and read and write the
// streams directly.
//
// On ScriptHook the platform supplies this package at build time, so a
// function never needs it in go.sum. To build or run a function on your own
// machine, go get scripthook.io/sdk.
package sdk

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

var (
	rawOnce   sync.Once
	rawBuf    []byte
	rawErr    error
	outMu     sync.Mutex
	outCalled bool
	start     = time.Now()
)

// ErrOutputCalled is returned by Output and OutputWithResponse after the first call.
var ErrOutputCalled = errors.New("sdk: Output already called")

// RawInput reads all of stdin to EOF. Cached: repeat calls return the same bytes.
func RawInput() ([]byte, error) {
	rawOnce.Do(func() { rawBuf, rawErr = io.ReadAll(bufio.NewReader(os.Stdin)) })
	return rawBuf, rawErr
}

// Input reads stdin and JSON-unmarshals it into v. Empty stdin leaves v untouched.
func Input(v any) error {
	b, err := RawInput()
	if err != nil {
		return err
	}
	if len(b) == 0 {
		return nil
	}
	return json.Unmarshal(b, v)
}

// Response controls the sync-webhook reply that carries the output.
type Response struct {
	Status  int
	Headers map[string]string
}

// Output writes v as the function's result on stdout. A []byte is written
// verbatim, a string as-is (with a trailing newline added if it has none), and
// anything else is JSON-encoded. Call it at most once: later calls write
// nothing and return ErrOutputCalled.
func Output(v any) error { return writeOutput(v, nil) }

// OutputWithResponse writes v as the body and sets the sync-webhook reply's
// status/headers via the response envelope. Call at most once.
func OutputWithResponse(v any, r Response) error { return writeOutput(v, &r) }

func writeOutput(v any, r *Response) error {
	outMu.Lock()
	defer outMu.Unlock()
	if outCalled {
		return ErrOutputCalled
	}
	// Build everything first: a call that fails here (a []byte body with a
	// Response, a value encoding/json rejects) hasn't used up the one output.
	b, err := serializeOutput(v, r)
	if err != nil {
		return err
	}
	outCalled = true
	_, err = os.Stdout.Write(b)
	return err
}

func serializeOutput(v any, r *Response) ([]byte, error) {
	if r != nil {
		if _, isBytes := v.([]byte); isBytes {
			return nil, errors.New("sdk: OutputWithResponse takes a string or JSON value, not []byte")
		}
		env := map[string]any{"body": v}
		if r.Status != 0 {
			env["status"] = r.Status
		}
		if r.Headers != nil {
			env["headers"] = r.Headers
		}
		// The webhook server unwraps {"$scripthook": {status, headers, body}}.
		return encodeJSON(map[string]any{"$scripthook": env})
	}
	switch b := v.(type) {
	case []byte:
		return b, nil
	case string:
		if !strings.HasSuffix(b, "\n") {
			b += "\n"
		}
		return []byte(b), nil
	default:
		return encodeJSON(v)
	}
}

// encodeJSON matches json.Encoder (HTML-escaped, trailing newline) but returns
// the bytes, so nothing is written when encoding fails.
func encodeJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Log, Warn, Error write a diagnostic line to stderr (never stdout).
func Log(args ...any)   { emit("LOG", args...) }
func Warn(args ...any)  { emit("WARN", args...) }
func Error(args ...any) { emit("ERROR", args...) }

func emit(level string, args ...any) {
	prefix := fmt.Sprintf("[+%dms %s] ", time.Since(start).Milliseconds(), level)
	// Sprintln space-joins args; every line gets the prefix, so a multi-line
	// message stays parseable.
	msg := strings.TrimSuffix(fmt.Sprintln(args...), "\n")
	var b strings.Builder
	for _, line := range strings.Split(msg, "\n") {
		b.WriteString(prefix + line + "\n")
	}
	io.WriteString(os.Stderr, b.String())
}

// TriggerRequest is the HTTP request that triggered a webhook run.
type TriggerRequest struct {
	Method        string         `json:"method"`
	URL           string         `json:"url"`
	Headers       map[string]any `json:"headers"`
	RemoteIP      string         `json:"remote_ip"`
	BodySizeBytes int            `json:"body_size_bytes"`
	ReceivedAt    string         `json:"received_at"`
}

// Request returns the triggering HTTP request (webhook runs only), parsed from
// SH_REQUEST. Returns (nil, nil) for cron/manual runs.
func Request() (*TriggerRequest, error) {
	s := os.Getenv("SH_REQUEST")
	if s == "" {
		return nil, nil
	}
	var r TriggerRequest
	if err := json.Unmarshal([]byte(s), &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// EmailDKIMVerdict is one DKIM signature's outcome on an inbound email.
type EmailDKIMVerdict struct {
	Domain string `json:"domain"`
	Result string `json:"result"` // pass | fail | temperror | permerror
}

// TriggerEmail is the envelope of the email that triggered an email run. The
// raw RFC822 message is stdin (RawInput); this is just the metadata.
type TriggerEmail struct {
	From         string             `json:"from"`
	EnvelopeFrom string             `json:"envelope_from"`
	To           string             `json:"to"`
	Subject      *string            `json:"subject"`
	MessageID    *string            `json:"message_id"`
	ReceivedAt   string             `json:"received_at"`
	SizeBytes    int                `json:"size_bytes"`
	RemoteIP     string             `json:"remote_ip"`
	SPF          string             `json:"spf"` // pass | fail | softfail | neutral | none | temperror | permerror
	DKIM         []EmailDKIMVerdict `json:"dkim"`
	TLS          bool               `json:"tls"`
}

// Email returns the triggering email's envelope + auth verdicts (email runs
// only), parsed from SH_EMAIL. Returns (nil, nil) for other runs.
func Email() (*TriggerEmail, error) {
	s := os.Getenv("SH_EMAIL")
	if s == "" {
		return nil, nil
	}
	var e TriggerEmail
	if err := json.Unmarshal([]byte(s), &e); err != nil {
		return nil, err
	}
	return &e, nil
}
