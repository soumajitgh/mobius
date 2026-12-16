package runner

import (
	"encoding/json"
	"testing"
)

func TestRefusePermission(t *testing.T) {
	got, _ := json.Marshal(refusePermission(json.RawMessage(`{"options":[{"optionId":"a","kind":"allow_once"},{"optionId":"r","kind":"reject_once"}]}`)))
	if string(got) != `{"outcome":{"optionId":"r","outcome":"selected"}}` {
		t.Fatalf("refusePermission() = %s", got)
	}
	got, _ = json.Marshal(refusePermission(json.RawMessage(`{"options":[{"optionId":"a","kind":"allow_once"}]}`)))
	if string(got) != `{"outcome":{"outcome":"cancelled"}}` {
		t.Fatalf("refusePermission() without a reject option = %s", got)
	}
}
