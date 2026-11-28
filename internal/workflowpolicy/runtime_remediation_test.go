package workflowpolicy

import (
	"os"
	"strings"
	"testing"
)

func TestRetiredRuntimePolicyCannotBeRenewed(t *testing.T) {
	body, err := os.ReadFile("../../security/runtime-remediation.json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"expires_at": "2026-11-21T00:00:00Z"`) {
		t.Fatal("the historical policy must remain expired; use vendor packages instead of renewing it")
	}
	if _, err := os.Stat("../../.github/workflows/runtime-remediation-watch.yml"); !os.IsNotExist(err) {
		t.Fatal("the retired backport must not retain a scheduled retirement job")
	}
}
