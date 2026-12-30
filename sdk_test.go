// SPDX-License-Identifier: MIT

package sdk

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"
)

// capture runs fn with os.Stdout and os.Stderr swapped for pipes, with a fresh
// output-once guard, and returns what was written to each.
func capture(t *testing.T, fn func()) (stdout, stderr string) {
	t.Helper()
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outW, errW
	outMu.Lock()
	outCalled = false
	outMu.Unlock()
	fn()
	outW.Close()
	errW.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	o, _ := io.ReadAll(outR)
	e, _ := io.ReadAll(errR)
	return string(o), string(e)
}

func TestOutputString(t *testing.T) {
	for in, want := range map[string]string{"hi": "hi\n", "hi\n": "hi\n", "": "\n"} {
		out, _ := capture(t, func() {
			if err := Output(in); err != nil {
				t.Fatal(err)
			}
		})
		if out != want {
			t.Errorf("Output(%q) wrote %q, want %q", in, out, want)
		}
	}
}

func TestOutputJSONAndBytes(t *testing.T) {
	out, _ := capture(t, func() { Output(map[string]int{"doubled": 42}) })
	if out != "{\"doubled\":42}\n" {
		t.Errorf("JSON output = %q", out)
	}
	out, _ = capture(t, func() { Output([]byte("raw")) })
	if out != "raw" {
		t.Errorf("[]byte output = %q, want it verbatim", out)
	}
}

func TestOutputOnlyOnce(t *testing.T) {
	var second error
	out, _ := capture(t, func() {
		Output("first")
		second = Output("second")
	})
	if out != "first\n" || !errors.Is(second, ErrOutputCalled) {
		t.Errorf("wrote %q, second call returned %v", out, second)
	}
}

func TestOutputWithResponse(t *testing.T) {
	out, _ := capture(t, func() {
		OutputWithResponse(map[string]string{"error": "bad signature"}, Response{Status: 400, Headers: map[string]string{"x-reason": "sig"}})
	})
	var env struct {
		S struct {
			Status  int               `json:"status"`
			Headers map[string]string `json:"headers"`
			Body    map[string]string `json:"body"`
		} `json:"$scripthook"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("envelope %q: %v", out, err)
	}
	if env.S.Status != 400 || env.S.Headers["x-reason"] != "sig" || env.S.Body["error"] != "bad signature" {
		t.Errorf("envelope = %+v", env.S)
	}
	var err error
	out, _ = capture(t, func() { err = OutputWithResponse([]byte("x"), Response{Status: 200}) })
	if err == nil || out != "" {
		t.Errorf("[]byte with a response: err=%v, wrote %q", err, out)
	}
}

func TestFailedOutputLeavesOutputUsable(t *testing.T) {
	var errBytes, errJSON, errOK error
	out, _ := capture(t, func() {
		errBytes = OutputWithResponse([]byte("x"), Response{Status: 200})
		errJSON = Output(map[string]any{"c": make(chan int)})
		errOK = Output("ok")
	})
	if errBytes == nil || errJSON == nil || errOK != nil || out != "ok\n" {
		t.Errorf("bytes err=%v, json err=%v, then err=%v and wrote %q", errBytes, errJSON, errOK, out)
	}
}

func TestLogPrefixesEveryLine(t *testing.T) {
	_, logs := capture(t, func() {
		Log("one\ntwo")
		Warn("careful", 3)
	})
	lines := strings.Split(strings.TrimSuffix(logs, "\n"), "\n")
	want := []*regexp.Regexp{
		regexp.MustCompile(`^\[\+\d+ms LOG\] one$`),
		regexp.MustCompile(`^\[\+\d+ms LOG\] two$`),
		regexp.MustCompile(`^\[\+\d+ms WARN\] careful 3$`),
	}
	if len(lines) != len(want) {
		t.Fatalf("logs = %q", logs)
	}
	for i, re := range want {
		if !re.MatchString(lines[i]) {
			t.Errorf("line %d = %q", i, lines[i])
		}
	}
}

func TestRequestAndEmail(t *testing.T) {
	t.Setenv("SH_REQUEST", `{"method":"POST","url":"https://hooks.scripthook.io/hooks/whk_x","headers":{"x-github-event":"push"},"remote_ip":"203.0.113.7","body_size_bytes":42,"received_at":"2026-01-15T09:24:00.000Z"}`)
	t.Setenv("SH_EMAIL", `{"from":"jane@example.com","subject":"Invoice #42","spf":"pass","dkim":[{"domain":"example.com","result":"pass"}],"tls":true}`)
	r, err := Request()
	if err != nil || r.Method != "POST" || r.RemoteIP != "203.0.113.7" || r.Headers["x-github-event"] != "push" || r.BodySizeBytes != 42 {
		t.Errorf("Request() = %+v, %v", r, err)
	}
	e, err := Email()
	if err != nil || e.From != "jane@example.com" || *e.Subject != "Invoice #42" || e.SPF != "pass" || e.DKIM[0].Result != "pass" || !e.TLS {
		t.Errorf("Email() = %+v, %v", e, err)
	}
	t.Setenv("SH_REQUEST", "")
	if r, err := Request(); r != nil || err != nil {
		t.Errorf("Request() off a webhook = %+v, %v; want nil, nil", r, err)
	}
}

func TestInput(t *testing.T) {
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	inW.WriteString(`{"n":21}`)
	inW.Close()
	old := os.Stdin
	os.Stdin = inR
	defer func() { os.Stdin = old }()
	var v struct{ N int }
	if err := Input(&v); err != nil || v.N != 21 {
		t.Errorf("Input = %+v, %v", v, err)
	}
	raw, _ := RawInput()
	if string(raw) != `{"n":21}` {
		t.Errorf("RawInput after Input = %q, want the cached bytes", raw)
	}
}
