// SPDX-License-Identifier: Unlicense OR MIT

package app

import (
	"fmt"
	"testing"
)

func TestCFHTMLRoundTrip(t *testing.T) {
	for _, frag := range []string{"<b>hi</b>", "<p>你好 👨‍👩‍👧</p>", ""} {
		enc := cfHTMLEncode([]byte(frag))
		if got := string(cfHTMLDecode(enc)); got != frag {
			t.Errorf("round trip of %q gave %q", frag, got)
		}
	}
	// Offsets are bytes of the whole entry, as other programs read them.
	enc := string(cfHTMLEncode([]byte("<i>x</i>")))
	var sh, eh, sf, ef int
	if _, err := fmtSscan(enc, &sh, &eh, &sf, &ef); err != nil {
		t.Fatal(err)
	}
	if eh != len(enc) || enc[sf:ef] != "<i>x</i>" || enc[sh:sh+6] != "<html>" {
		t.Errorf("offsets %d %d %d %d do not fit %q", sh, eh, sf, ef, enc)
	}
}

func TestCFHTMLDecodeWithoutHeader(t *testing.T) {
	if got := string(cfHTMLDecode([]byte("<b>a</b>\x00"))); got != "<b>a</b>" {
		t.Errorf("got %q", got)
	}
}

func fmtSscan(s string, sh, eh, sf, ef *int) (int, error) {
	return fmt.Sscanf(s, "Version:0.9\r\nStartHTML:%d\r\nEndHTML:%d\r\nStartFragment:%d\r\nEndFragment:%d\r\n", sh, eh, sf, ef)
}
