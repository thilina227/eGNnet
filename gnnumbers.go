package main

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
)

var gnNoDigits = regexp.MustCompile(`\d+`)

// sortByGNNo orders GN division rows the way officers read them: by the
// traditional GN number ("598", "620", "621A", ..., "J 212"), numerically on
// its first run of digits, with divisions that have no number last (in their
// existing LIFe-code order).
func sortByGNNo(rows []map[string]any) {
	key := func(r map[string]any) (bool, int, string) {
		no := ""
		if v := r["gn_no"]; v != nil {
			no = fmt.Sprint(v)
		}
		if no == "" {
			return true, 0, ""
		}
		n, _ := strconv.Atoi(gnNoDigits.FindString(no))
		return false, n, no
	}
	sort.SliceStable(rows, func(i, j int) bool {
		ei, ni, si := key(rows[i])
		ej, nj, sj := key(rows[j])
		if ei != ej {
			return !ei
		}
		if ni != nj {
			return ni < nj
		}
		return si < sj
	})
}
