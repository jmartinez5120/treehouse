package term

import (
	"os/exec"
	"testing"
)

func TestStyleOSC(t *testing.T) {
	st := &Style{Title: "api · feat/x 100%", BG: "#00080F", FG: "#CDF6FF", Accent: "#18DCFF", Sel: "#062C3F"}
	out, err := exec.Command("sh", "-c", st.osc()).Output()
	if err != nil {
		t.Fatal(err)
	}
	want := "\x1b]11;#00080F\x07\x1b]10;#CDF6FF\x07\x1b]12;#18DCFF\x07\x1b]17;#062C3F\x07\x1b]2;api · feat/x 100%\x07"
	if string(out) != want {
		t.Errorf("osc wrote %q\nwant %q", out, want)
	}
}
