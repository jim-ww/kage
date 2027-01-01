// Package keywords puts key fingerprints into words, easier to read aloud
// than hex: each 8 hex digits are three words, for their first 10 bits, the
// next 11 and the last 11. The words are BIP 39's English list (english.txt,
// unchanged; see LICENSE), as in clove, so that the two show the same ones.
package keywords

import (
	_ "embed"
	"strconv"
	"strings"
)

//go:embed english.txt
var list string

var words = strings.Fields(list)

// Of is fingerprint, hex with or without spaces, in words, three to a group;
// nil if it isn't a whole number of groups.
func Of(fingerprint string) []string {
	hex := strings.ReplaceAll(fingerprint, " ", "")
	if hex == "" || len(hex)%8 != 0 {
		return nil
	}
	var groups []string
	for ; hex != ""; hex = hex[8:] {
		n, err := strconv.ParseUint(hex[:8], 16, 32)
		if err != nil {
			return nil
		}
		groups = append(groups, words[n>>22]+" "+words[n>>11&2047]+" "+words[n&2047])
	}
	return groups
}
