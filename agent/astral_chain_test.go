//go:build windows

package main

import "testing"

func TestParseAstralTotalCount(t *testing.T) {
	cases := map[string]int{
		"":     300,
		"1":    1,
		"300":  300,
		"1000": 1000,
		"3000": 3000,
		"5000": 3000,
		"0":    300,
		"-5":   300,
		"abc":  300,
	}
	for in, want := range cases {
		if got := parseAstralTotalCount(in); got != want {
			t.Errorf("parseAstralTotalCount(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestAstralChainStateSplitsInto300BatchesWithMidClaims(t *testing.T) {
	st := &AstralChainState{}
	st.Init(1000)

	// Pre-claim proceeds to battle.
	if goBattle, phase := st.ConsumeClaimPhase(); !goBattle || phase != "pre" {
		t.Fatalf("pre-claim: got (goBattle=%v, phase=%q), want (true, pre)", goBattle, phase)
	}

	wantBatches := []int{300, 300, 300, 100}
	for i, wantBatch := range wantBatches {
		round, batch, _, total := st.NextBatch()
		if round != i+1 || batch != wantBatch || total != 1000 {
			t.Fatalf("round %d: got (round=%d, batch=%d, total=%d), want (%d, %d, 1000)",
				i+1, round, batch, total, i+1, wantBatch)
		}
		cont, done, rem, _ := st.FinishRound(batch, true, false)
		wantCont := i < len(wantBatches)-1
		if cont != wantCont {
			t.Fatalf("round %d FinishRound: cont=%v, want %v (done=%d, rem=%d)", i+1, cont, wantCont, done, rem)
		}
		goBattle, phase := st.ConsumeClaimPhase()
		if wantCont {
			if !goBattle || phase != "mid" {
				t.Fatalf("round %d mid-claim: got (goBattle=%v, phase=%q), want (true, mid)", i+1, goBattle, phase)
			}
		} else {
			if goBattle || phase != "post" {
				t.Fatalf("final post-claim: got (goBattle=%v, phase=%q), want (false, post)", goBattle, phase)
			}
		}
	}
}

func TestAstralChainStateStopsOnOutOfAP(t *testing.T) {
	st := &AstralChainState{}
	st.Init(3000)

	_, _ = st.ConsumeClaimPhase()
	_, batch, _, _ := st.NextBatch()
	if batch != 300 {
		t.Fatalf("expected batch 300, got %d", batch)
	}
	cont, done, rem, total := st.FinishRound(42, false, true)
	if cont {
		t.Fatalf("expected stop on out-of-AP, got continue")
	}
	if done != 42 || rem != 2958 || total != 3000 {
		t.Fatalf("got (done=%d, rem=%d, total=%d), want (42, 2958, 3000)", done, rem, total)
	}
	if goBattle, phase := st.ConsumeClaimPhase(); goBattle || phase != "post" {
		t.Fatalf("after out-of-AP claim: got (goBattle=%v, phase=%q), want (false, post)", goBattle, phase)
	}
}

func TestAstralChainStateResumeAfterDisconnectOrRestart(t *testing.T) {
	st := &AstralChainState{}
	st.Init(1000)
	_, batch, _, _ := st.NextBatch()
	if batch != 300 {
		t.Fatalf("round 1 batch=%d, want 300", batch)
	}
	// Disconnect mid-round after 45 battles.
	done, rem, total := st.RecordPartialProgress(45)
	if done != 45 || rem != 955 || total != 1000 {
		t.Fatalf("partial: got (%d, %d, %d), want (45, 955, 1000)", done, rem, total)
	}
	// In-process relogin re-entering lobby claims and continues to battle.
	if goBattle, phase := st.ConsumeClaimPhase(); !goBattle || phase != "mid" {
		t.Fatalf("post-disconnect relogin claim: got (goBattle=%v, phase=%q), want (true, mid)", goBattle, phase)
	}

	// Simulate PC restart restoring from snapshot (total=1000, resume_completed=45).
	resumed := &AstralChainState{}
	resumed.InitResume(total, done)
	rTotal, rDone, rRem := resumed.Snapshot()
	if rTotal != 1000 || rDone != 45 || rRem != 955 {
		t.Fatalf("resumed snapshot: got (%d, %d, %d), want (1000, 45, 955)", rTotal, rDone, rRem)
	}
	_, nextBatch, _, _ := resumed.NextBatch()
	if nextBatch != 300 {
		t.Fatalf("resumed batch=%d, want 300", nextBatch)
	}
}

func TestAstralChainStateDisconnectThenFullRoundContinues(t *testing.T) {
	st := &AstralChainState{}
	st.Init(3000)

	if goBattle, phase := st.ConsumeClaimPhase(); !goBattle || phase != "pre" {
		t.Fatalf("pre-claim: got (goBattle=%v, phase=%q), want (true, pre)", goBattle, phase)
	}
	if _, batch, _, _ := st.NextBatch(); batch != 300 {
		t.Fatalf("round 1 batch=%d, want 300", batch)
	}

	// Disconnect after 73 battles in round 1.
	done, rem, _ := st.RecordPartialProgress(73)
	if done != 73 || rem != 2927 {
		t.Fatalf("partial: got (done=%d, rem=%d), want (73, 2927)", done, rem)
	}

	if goBattle, phase := st.ConsumeClaimPhase(); !goBattle || phase != "mid" {
		t.Fatalf("relogin claim: got (goBattle=%v, phase=%q), want (true, mid)", goBattle, phase)
	}
	if _, batch, _, _ := st.NextBatch(); batch != 300 {
		t.Fatalf("round 2 batch=%d, want 300", batch)
	}

	// Full 300-battle round finishes normally and must continue to round 3.
	cont, done, rem, _ := st.FinishRound(300, true, false)
	if !cont || done != 373 || rem != 2627 {
		t.Fatalf("after round 2: got (cont=%v, done=%d, rem=%d), want (true, 373, 2627)", cont, done, rem)
	}
	if goBattle, phase := st.ConsumeClaimPhase(); !goBattle || phase != "mid" {
		t.Fatalf("round 2 mid-claim: got (goBattle=%v, phase=%q), want (true, mid)", goBattle, phase)
	}
	if _, batch, _, _ := st.NextBatch(); batch != 300 {
		t.Fatalf("round 3 batch=%d, want 300", batch)
	}
}
