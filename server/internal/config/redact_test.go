package config

import (
	"bytes"
	"fmt"
	"testing"
)

func TestRedactLogs(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef"
	for _, tc := range []struct{ name, address, line, want string }{
		{"rpc key", "https://rpc.example/v3/" + key, "dial https://rpc.example/v3/" + key + " failed", "dial https://rpc.example failed"},
		{"rpc key in a client error", "https://user:pw@rpc.example/v3/" + key, `Post "https://user:***@rpc.example/v3/` + key + `": EOF`, `Post "https://user:***@rpc.example/v3/[hidden]": EOF`},
		{"rpc key in the query", "https://rpc.example/?apikey=" + key, "key " + key, "key [hidden]"},
		{"mongo password", "mongodb://app:s3cret@db1:27017,db2:27017/rwa", "connected to mongodb://app:s3cret@db1:27017,db2:27017/rwa", "connected to mongodb://db1:27017,db2:27017"},
		{"escaped password", "mongodb://app:s3%40cret@db1/rwa", "auth s3@cret, s3%40cret", "auth [hidden], [hidden]"},
		{"rpc key as the user", "https://" + key + "@rpc.example", "user " + key, "user [hidden]"},
		{"rpc key with a placeholder password", "https://" + key + ":x@rpc.example", `Post "https://` + key + `:***@rpc.example": next`, `Post "https://[hidden]:***@rpc.example": next`},
		{"short password", "mongodb://app:abc@db1/rwa", "mongodb://app:abc@db1/rwa: abc", "mongodb://db1: abc"},
		{"nothing to hide", "http://127.0.0.1:8545", "connected to http://127.0.0.1:8545", "connected to http://127.0.0.1:8545"},
		{"no address", "", "started", "started"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			line := tc.line + "\n"
			n, err := fmt.Fprint(RedactLogs(&out, tc.address), line)
			if err != nil || n != len(line) {
				t.Fatalf("wrote %d bytes, error %v, want %d", n, err, len(line))
			}
			if got := out.String(); got != tc.want+"\n" {
				t.Errorf("log = %q, want %q", got, tc.want)
			}
		})
	}
}
