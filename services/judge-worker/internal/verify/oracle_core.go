package verify

import (
	"bytes"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/thep1ckaxe91/AlgoBloom/services/judge-worker/internal/contracts"
)

// Pure part of the oracle: output comparison, usability rule and flag notes. No I/O.

const (
	oracleNoteInput    = 180
	oracleNoteOutput   = 90
	oracleNoteMax      = 500
	defaultFloatDigits = 6
)

// smallTestN is the size of the small tests: min(small_max_n, smallest tier max_n), at least 1.
func smallTestN(smallMaxN int, tiers []contracts.SubtaskTierPayload) int {
	n := smallMaxN
	for _, t := range tiers {
		if t.MaxN > 0 && t.MaxN < n {
			n = t.MaxN
		}
	}
	if n < 1 {
		n = 1
	}
	return n
}

// oracleUsable: the comparison counts only when at least half of the small tests gave a decision.
func oracleUsable(decided, total int) bool {
	return decided > 0 && decided*2 >= total
}

// outputsAgree compares reference and brute-force output for one small test.
func outputsAgree(kind contracts.OutputKind, precision int, ref, brute []byte) bool {
	if kind == contracts.OutputFloat {
		if precision <= 0 {
			precision = defaultFloatDigits
		}
		return floatsMatch(ref, brute, precision)
	}
	return sameTokens(ref, brute)
}

func inputInvalidFlag(input []byte, why string) contracts.OracleFlag {
	return contracts.OracleFlag{Code: contracts.FlagInputInvalid, Note: clipNote(fmt.Sprintf(
		"The generator printed an input that breaks the statement's constraints. Input: %s | validator says: %s",
		clip(input, oracleNoteInput), clip([]byte(why), oracleNoteOutput)))}
}

func mismatchFlag(input, ref, brute []byte) contracts.OracleFlag {
	return contracts.OracleFlag{Code: contracts.FlagOracleMismatch, Note: clipNote(fmt.Sprintf(
		"On a small generated test the reference solution's output differs from an independent brute force "+
			"written from the statement. Input: %s | reference prints: %s | brute force prints: %s",
		clip(input, oracleNoteInput), clip(ref, oracleNoteOutput), clip(brute, oracleNoteOutput)))}
}

func rejectsReferenceFlag(input, ref []byte) contracts.OracleFlag {
	return contracts.OracleFlag{Code: contracts.FlagOracleRejectsReference, Note: clipNote(fmt.Sprintf(
		"On a small generated test an independent answer checker written from the statement rejects the "+
			"reference solution's output. Input: %s | reference prints: %s",
		clip(input, oracleNoteInput), clip(ref, oracleNoteOutput)))}
}

func sameTokens(a, b []byte) bool {
	fa, fb := bytes.Fields(a), bytes.Fields(b)
	if len(fa) != len(fb) {
		return false
	}
	for i := range fa {
		if !bytes.Equal(fa[i], fb[i]) {
			return false
		}
	}
	return true
}

// floatsMatch mirrors DMOJ `floats` (absolute or relative error up to 10^-precision, empty lines ignored).
func floatsMatch(output, answer []byte, precision int) bool {
	lines := func(b []byte) [][]byte {
		var out [][]byte
		for _, l := range bytes.Split(b, []byte("\n")) {
			if len(bytes.TrimSpace(l)) > 0 {
				out = append(out, l)
			}
		}
		return out
	}
	outLines, ansLines := lines(output), lines(answer)
	if len(outLines) != len(ansLines) {
		return false
	}
	eps := math.Pow(10, -float64(precision))
	for i := range outLines {
		got, want := bytes.Fields(outLines[i]), bytes.Fields(ansLines[i])
		if len(got) != len(want) {
			return false
		}
		for j := range got {
			w, errW := strconv.ParseFloat(string(want[j]), 64)
			if errW != nil {
				if !bytes.Equal(got[j], want[j]) {
					return false
				}
				continue
			}
			g, errG := strconv.ParseFloat(string(got[j]), 64)
			if errG != nil || math.IsNaN(g) {
				return false
			}
			if !(math.Abs(g-w) <= eps || (math.Abs(w) >= eps && math.Abs(1-g/w) <= eps)) {
				return false
			}
		}
	}
	return true
}

func clip(b []byte, limit int) string {
	s := strings.ToValidUTF8(string(b), "?")
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit]) + "…"
}

func clipNote(s string) string {
	if utf8.RuneCountInString(s) <= oracleNoteMax {
		return s
	}
	return string([]rune(s)[:oracleNoteMax])
}
