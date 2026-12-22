package kernel

import "testing"

func TestValidMailAddress(t *testing.T) {
	for a, want := range map[string]bool{"ana@example.com": true, "a.b+c@mail.example.co.uk": true, "Ana <ana@example.com>": false, "ana@example": false,
		"ana@[192.0.2.1]": false, "询价@example.com": false, "ana@example.com\r\nBcc: x@example.com": false, "a@b@example.com": false, "": false,
		"ana@example.com,bo@example.com": false, `"a b"@example.com`: false, "@example.com": false, "ana": false} {
		if ValidMailAddress(a) != want {
			t.Errorf("ValidMailAddress(%q) = %v", a, !want)
		}
	}
}
