package dto

import "testing"

func TestAgentResultValidate(t *testing.T) {
	for _, c := range []struct {
		r  AgentResult
		ok bool
	}{
		{AgentResult{Status: "done", Summary: "s"}, true},
		{AgentResult{Status: "done"}, false},
		{AgentResult{Status: "blocked", BlockedReason: "why"}, true},
		{AgentResult{Status: "blocked"}, false},
		{AgentResult{Status: "maybe", Summary: "s"}, false},
	} {
		if err := c.r.Validate(); (err == nil) != c.ok {
			t.Errorf("%+v: err = %v", c.r, err)
		}
	}
}
