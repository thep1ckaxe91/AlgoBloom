package service

import (
	"testing"

	gwredis "github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/redis"
)

func TestReviewTier(t *testing.T) {
	flag := []gwredis.OracleFlag{{Code: "ORACLE_MISMATCH", Note: "n"}}
	revised := &verifyState{revisions: []map[string]any{{"attempt": 1}}}
	cases := []struct {
		name     string
		msg      gwredis.VerifyResultMessage
		st       *verifyState
		oracleOn bool
		want     string
	}{
		{"failed", gwredis.VerifyResultMessage{Verified: false, OracleStatus: "checked"}, nil, true, tierRed},
		{"oracle off, clean", gwredis.VerifyResultMessage{Verified: true}, nil, false, tierGreen},
		{"oracle off, revised", gwredis.VerifyResultMessage{Verified: true}, revised, false, tierYellow},
		{"oracle checked, clean", gwredis.VerifyResultMessage{Verified: true, OracleStatus: "checked"}, &verifyState{}, true, tierGreen},
		{"oracle checked, flagged", gwredis.VerifyResultMessage{Verified: true, OracleStatus: "checked", OracleFlags: flag}, nil, true, tierYellow},
		{"oracle unusable", gwredis.VerifyResultMessage{Verified: true, OracleStatus: "unusable"}, &verifyState{}, true, tierYellow},
		{"oracle error", gwredis.VerifyResultMessage{Verified: true, OracleStatus: "error"}, &verifyState{}, true, tierYellow},
		{"oracle on, test-oracle failed", gwredis.VerifyResultMessage{Verified: true}, &verifyState{}, true, tierYellow},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := reviewTier(tc.msg, tc.st, tc.oracleOn); got != tc.want {
				t.Fatalf("reviewTier = %q, want %q", got, tc.want)
			}
		})
	}
}
