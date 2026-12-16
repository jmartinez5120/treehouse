package term

import "testing"

func TestTabNote(t *testing.T) {
	for in, want := range map[string]string{"1/1": "", "2/3": " · tab 2 of 3", "": ""} {
		if got := tabNote(in); got != want {
			t.Errorf("tabNote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAgentsListsOnlyAgentsWithATerminal(t *testing.T) {
	for _, a := range Agents() {
		if a.TTY == "" || !agentNames[a.Name] {
			t.Errorf("not an agent in a terminal: %+v", a)
		}
	}
}
