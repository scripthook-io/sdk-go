# scripthook.io/sdk

The optional helper for Go functions on [ScriptHook](https://scripthook.io).

A ScriptHook function is a plain program: it reads its input on stdin, writes its result to
stdout, and logs to stderr. This package is a small layer over those three streams, with no
dependencies outside the standard library.

```go
package main

import "scripthook.io/sdk"

func main() {
	var in struct{ N int }
	if err := sdk.Input(&in); err != nil {
		sdk.Error("bad input:", err)
		return
	}
	sdk.Log("doubling", in.N)
	sdk.Output(map[string]int{"doubled": in.N * 2})
}
```

Because it's just streams, the same program runs anywhere:

```bash
echo '{"n": 21}' | go run .
# {"doubled":42}
```

## Install

On ScriptHook there's nothing to install: the build adds this package from your import, like any
dependency. To build or
run a function on your own machine:

```bash
go get scripthook.io/sdk
```

## API

| | |
|---|---|
| `Input(&v)` | unmarshals stdin's JSON into `v` (leaves it untouched when stdin is empty) |
| `RawInput()` | stdin as bytes, for the exact bytes (to verify a signature, for example) |
| `Output(v)` | writes the result: a `string` as-is, `[]byte` verbatim, anything else as JSON. Call it once |
| `OutputWithResponse(v, sdk.Response{Status, Headers})` | also sets a webhook's HTTP status and headers |
| `Log()`, `Warn()`, `Error()` | log lines on stderr, never mixed into the output |
| `Request()` | the webhook request that started the run (method, URL, headers, caller IP), or `nil` |
| `Email()` | the envelope of the email that started the run (sender, subject, SPF and DKIM results), or `nil` |

Full docs: [docs.scripthook.io](https://docs.scripthook.io/languages/go).

## License

MIT
