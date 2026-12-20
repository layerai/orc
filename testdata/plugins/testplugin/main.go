// Command testplugin is the plugin orc's tests run. It exercises every host
// function and the error contract; it is not an example of a useful plugin.
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o testplugin.wasm .
package main

import (
	"encoding/json"

	"github.com/extism/go-pdk"
)

func main() {}

// ---- Host functions ----

//go:wasmimport extism:host/user orc_http
func orcHTTP(ptr uint64) uint64

//go:wasmimport extism:host/user orc_store_fetch
func orcStoreFetch(ptr uint64) uint64

//go:wasmimport extism:host/user orc_store_read
func orcStoreRead(ptr uint64) uint64

//go:wasmimport extism:host/user orc_store_put
func orcStorePut(ptr uint64) uint64

//go:wasmimport extism:host/user orc_log
func orcLog(ptr uint64)

// hostCall sends v as JSON to a host function and returns its JSON reply.
func hostCall(fn func(uint64) uint64, v any) []byte {
	data, _ := json.Marshal(v)
	in := pdk.AllocateBytes(data)
	out := pdk.FindMemory(fn(in.Offset()))

	return out.ReadBytes()
}

// ---- Exports ----

//go:wasmexport describe
func describe() int32 {
	return output(map[string]any{
		"protocol":  "orc-plugin/v1",
		"name":      "testplugin",
		"version":   "0.0.1",
		"types":     []string{"generator"},
		"generator": map[string]any{"recipes": []string{"image.*", "test.*"}},
		"permissions": map[string]any{
			"hosts": []string{"127.0.0.1"},
			"credentials": []map[string]string{
				{"name": "test", "description": "A token for the test server"},
				{"name": "key", "description": "A key the test server takes in the URL", "query": "key"},
			},
		},
	})
}

// echo returns its input.
//
//go:wasmexport echo
func echo() int32 {
	pdk.Output(pdk.Input())
	return 0
}

// http passes its input to orc_http and returns the host's reply.
//
//go:wasmexport http
func httpCall() int32 {
	var req map[string]any
	if err := pdk.InputJSON(&req); err != nil {
		return fail("invalid_input", err.Error(), false)
	}

	pdk.Output(hostCall(orcHTTP, req))
	return 0
}

// store_fetch passes its input to orc_store_fetch and returns the reply.
//
//go:wasmexport store_fetch
func storeFetch() int32 {
	var req map[string]any
	if err := pdk.InputJSON(&req); err != nil {
		return fail("invalid_input", err.Error(), false)
	}

	pdk.Output(hostCall(orcStoreFetch, req))
	return 0
}

// store_read passes its input to orc_store_read and returns the reply.
//
//go:wasmexport store_read
func storeRead() int32 {
	var req map[string]any
	if err := pdk.InputJSON(&req); err != nil {
		return fail("invalid_input", err.Error(), false)
	}

	pdk.Output(hostCall(orcStoreRead, req))
	return 0
}

// store_put passes its input to orc_store_put and returns the reply.
//
//go:wasmexport store_put
func storePut() int32 {
	var req map[string]any
	if err := pdk.InputJSON(&req); err != nil {
		return fail("invalid_input", err.Error(), false)
	}

	pdk.Output(hostCall(orcStorePut, req))
	return 0
}

// log writes its input as a log line.
//
//go:wasmexport log
func logLine() int32 {
	var message string
	if err := pdk.InputJSON(&message); err != nil {
		return fail("invalid_input", err.Error(), false)
	}

	data, _ := json.Marshal(map[string]string{"level": "warn", "message": message})
	line := pdk.AllocateBytes(data)
	orcLog(line.Offset())

	return output(map[string]bool{"ok": true})
}

// config returns a config value, to show what plugins can read.
//
//go:wasmexport config
func config() int32 {
	var key string
	if err := pdk.InputJSON(&key); err != nil {
		return fail("invalid_input", err.Error(), false)
	}

	value, ok := pdk.GetConfig(key)
	return output(map[string]any{"value": value, "found": ok})
}

// fail returns a retryable rate limit error.
//
//go:wasmexport fail
func failCall() int32 {
	return fail("rate_limited", "slow down", true)
}

// spin never returns, to test timeouts.
//
//go:wasmexport spin
func spin() int32 {
	n := 0
	for {
		n++
	}
}

// ---- Helpers ----

func output(v any) int32 {
	if err := pdk.OutputJSON(v); err != nil {
		return fail("internal", err.Error(), false)
	}
	return 0
}

func fail(code, message string, retryable bool) int32 {
	data, _ := json.Marshal(map[string]any{"code": code, "message": message, "retryable": retryable})
	pdk.SetErrorString(string(data))
	return 1
}
