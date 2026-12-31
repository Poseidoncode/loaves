// SPDX-License-Identifier: Unlicense OR MIT

package app

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

// cfHTMLEncode wraps an HTML fragment in the "HTML Format" that Windows
// programs put on the clipboard: a header of byte offsets, then the
// document with StartFragment and EndFragment comments.
func cfHTMLEncode(fragment []byte) []byte {
	const hdr = "Version:0.9\r\nStartHTML:%010d\r\nEndHTML:%010d\r\nStartFragment:%010d\r\nEndFragment:%010d\r\n"
	pre := "<html><body>\r\n<!--StartFragment-->"
	post := "<!--EndFragment-->\r\n</body></html>"
	hlen := len(fmt.Sprintf(hdr, 0, 0, 0, 0))
	startHTML := hlen
	startFrag := startHTML + len(pre)
	endFrag := startFrag + len(fragment)
	endHTML := endFrag + len(post)
	var b bytes.Buffer
	fmt.Fprintf(&b, hdr, startHTML, endHTML, startFrag, endFrag)
	b.WriteString(pre)
	b.Write(fragment)
	b.WriteString(post)
	return b.Bytes()
}

// cfHTMLDecode returns the fragment of an "HTML Format" clipboard entry,
// or the whole input when it has no header.
func cfHTMLDecode(data []byte) []byte {
	field := func(name string) (int, bool) {
		i := bytes.Index(data, []byte(name+":"))
		if i < 0 {
			return 0, false
		}
		rest := data[i+len(name)+1:]
		end := bytes.IndexAny(rest, "\r\n")
		if end < 0 {
			end = len(rest)
		}
		n, err := strconv.Atoi(strings.TrimSpace(string(rest[:end])))
		return n, err == nil
	}
	s, ok1 := field("StartFragment")
	e, ok2 := field("EndFragment")
	if !ok1 || !ok2 || s < 0 || e < s || e > len(data) {
		return bytes.TrimRight(data, "\x00")
	}
	return data[s:e]
}
