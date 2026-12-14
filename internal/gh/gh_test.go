package gh

import "testing"

func TestParseRemote(t *testing.T) {
	cases := map[string][3]string{
		"git@github.com:acme/payments-api.git":     {"github.com", "acme", "payments-api"},
		"https://github.com/acme/payments-api":     {"github.com", "acme", "payments-api"},
		"https://github.com/acme/payments-api.git": {"github.com", "acme", "payments-api"},
		"ssh://git@ssh.github.com:443/acme/x.git":  {"github.com", "acme", "x"},
		"https://ghe.corp.com/team/svc.git":        {"ghe.corp.com", "team", "svc"},
	}
	for in, want := range cases {
		h, o, n, ok := ParseRemote(in)
		if !ok || h != want[0] || o != want[1] || n != want[2] {
			t.Errorf("%s → %s %s %s %v", in, h, o, n, ok)
		}
	}
}

func TestExtractFailure(t *testing.T) {
	log := `2026-12-12T15:00:00.0000000Z ##[group]Run pnpm lint
2026-12-12T15:00:01.0000000Z ok
2026-12-12T15:00:02.0000000Z ##[group]Run pnpm test:integration
2026-12-12T15:00:03.0000000Z PASS test/a.spec.ts
2026-12-12T15:00:04.0000000Z FAIL test/integration/outbox/relay.spec.ts
2026-12-12T15:00:05.0000000Z   ● relay › publishes pending rows in order
2026-12-12T15:00:06.0000000Z Tests: 3 failed, 41 passed, 44 total
2026-12-12T15:00:07.0000000Z ##[error]Process completed with exit code 1.`
	f := ExtractFailure(Job{Name: "integration", Steps: []Step{{Name: "pnpm test:integration", Conclusion: "failure"}}}, log)
	if f.ExitCode != "1" || f.Step != "pnpm test:integration" || f.Lines[0] != "FAIL test/integration/outbox/relay.spec.ts" || f.Summary != "Tests: 3 failed, 41 passed, 44 total" {
		t.Fatalf("%+v", f)
	}
}
