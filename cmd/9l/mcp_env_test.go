package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestResolveMCPCallEnv(t *testing.T) {
	setPassEnvVariables(t)
	t.Setenv("QUA135_ALLOW_ONLY", passEnvSecret)
	server := mcpServer{
		passEnv:  []string{"QUA135_SIDE_BASE_URL", "QUA135_SIDE_PORT", "NODE_OPTIONS"},
		allowEnv: []string{"QUA135_ALLOW_ONLY", "QUA135_SIDE_BASE_URL"},
	}
	defaults, err := server.resolveCallEnv(nil)
	if err != nil || defaults.Values["QUA135_SIDE_BASE_URL"] != passEnvSecret {
		t.Fatal("startup default missing")
	}
	for _, name := range []string{"QUA135_SIDE_PORT", "QUA135_ALLOW_ONLY"} {
		if _, ok := defaults.Values[name]; ok {
			t.Fatalf("%s was unexpectedly forwarded", name)
		}
	}
	override, err := server.resolveCallEnv(json.RawMessage(`{"QUA135_SIDE_BASE_URL":"","QUA135_SIDE_PORT":"4567","QUA135_ALLOW_ONLY":"local"}`))
	wantNames := []string{"NODE_OPTIONS", "QUA135_ALLOW_ONLY", "QUA135_SIDE_BASE_URL", "QUA135_SIDE_PORT"}
	if err != nil || !reflect.DeepEqual(override.Names, wantNames) {
		t.Fatal("unexpected override names or resolution error")
	}
	if value, ok := override.Values["QUA135_SIDE_BASE_URL"]; !ok || value != "" ||
		override.Values["QUA135_SIDE_PORT"] != "4567" || override.Values["QUA135_ALLOW_ONLY"] != "local" {
		t.Fatal("override values were not preserved")
	}
	again, err := server.resolveCallEnv(nil)
	if err != nil || !reflect.DeepEqual(again, defaults) {
		t.Fatal("override altered startup defaults")
	}
	if strings.Contains(mustJSON(t, defaults), passEnvSecret) {
		t.Fatal("snapshot serialized a startup value")
	}

	for _, input := range []string{
		`null`, `[]`, `{"QUA135_UNKNOWN":"marker"}`, `{"QUA135!":"marker"}`,
		`{"QUA135_ALLOW_ONLY":null}`, `{"QUA135_ALLOW_ONLY":12}`,
		`{"QUA135_ALLOW_ONLY":"marker\u0000"}`, `{"QUA135_ALLOW_ONLY":"marker","QUA135_ALLOW_ONLY":""}`,
		`{"NODE_OPTIONS":"marker"}`, `{"playwright_json_output_file":"marker"}`,
		`{"QUA135_ALLOW_ONLY":"` + strings.Repeat("x", mcpMaxEnvValueBytes+1) + `"}`,
	} {
		if _, err := server.resolveCallEnv(json.RawMessage(input)); err == nil || strings.Contains(err.Error(), "marker") {
			t.Fatal("invalid input accepted or reflected in error")
		}
	}
}
