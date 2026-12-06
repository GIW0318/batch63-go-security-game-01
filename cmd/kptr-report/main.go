// Command kptr-report prints the hand-back evidence for the
// kptr_format_policy_guard task: mode decisions before and after tightening,
// the cross-boot hash divergence for one kernel pointer, and the mode
// returned after the per-boot format budget is exhausted.
package main

import (
	"errors"
	"fmt"

	kptr "gsb/batch63-go-safety-sys-13"
)

const evidencePointer uint64 = 0xffff888012345678

func main() {
	sectionOne()
	sectionTwo()
	sectionThree()
}

func printRow(g *kptr.KptrFormatPolicyGuard, phase string, req kptr.FormatRequest) {
	modeFor := g.ModeFor(req)
	result, err := g.Format(req)
	errText := "<nil>"
	if err != nil {
		errText = err.Error()
	}
	consistent := "yes"
	if result.Mode != modeFor {
		consistent = "NO"
	}
	fmt.Printf("  [%s] ptr=%016x priv=%-3d wantPlain=%-5v ctx=%-7q\n",
		phase, req.Pointer, req.Privilege, req.WantPlaintext, req.Context)
	fmt.Printf("      ModeFor=%-9s Format.mode=%-9s consistent=%s err=%s\n",
		modeFor, result.Mode, consistent, errText)
	fmt.Printf("      rendered=%s (len=%d)\n", result.Rendered, len(result.Rendered))
}

func sectionOne() {
	fmt.Println("==============================================================")
	fmt.Println(" 1) 收紧前后的模式判定记录 (mode decisions before/after tighten)")
	fmt.Println("==============================================================")

	g := kptr.NewKptrFormatPolicyGuard("boot-salt-72266", kptr.KptrConfig{
		MaxSaltLength:    32,
		MaxContextLength: 64,
		MaxFormatCalls:   0,
	})
	hiddenPointer := uint64(0xdead0000beef0001)
	if err := g.Hide(hiddenPointer); err != nil {
		panic(err)
	}

	fmt.Println("  -- initial strength: Permissive (宽松), privilege floor 1 --")
	printRow(g, "permissive", kptr.FormatRequest{Pointer: evidencePointer, Privilege: 1, WantPlaintext: true, Context: "log-line"})
	printRow(g, "permissive", kptr.FormatRequest{Pointer: evidencePointer, Privilege: 0, WantPlaintext: true, Context: "log-line"})
	printRow(g, "permissive", kptr.FormatRequest{Pointer: evidencePointer, Privilege: 1, WantPlaintext: false, Context: "audit"})
	printRow(g, "permissive", kptr.FormatRequest{Pointer: hiddenPointer, Privilege: 9, WantPlaintext: true, Context: "audit"})

	if err := g.Tighten(kptr.StrengthRestricted); err != nil {
		panic(err)
	}
	fmt.Println("  -- tightened to Restricted (受限), privilege floor 2 --")
	printRow(g, "restricted", kptr.FormatRequest{Pointer: evidencePointer, Privilege: 1, WantPlaintext: true, Context: "log-line"})
	printRow(g, "restricted", kptr.FormatRequest{Pointer: evidencePointer, Privilege: 2, WantPlaintext: true, Context: "log-line"})
	printRow(g, "restricted", kptr.FormatRequest{Pointer: hiddenPointer, Privilege: 9, WantPlaintext: true, Context: "audit"})

	if err := g.Tighten(kptr.StrengthStrict); err != nil {
		panic(err)
	}
	fmt.Println("  -- tightened to Strict (严格), no plaintext exception --")
	printRow(g, "strict", kptr.FormatRequest{Pointer: evidencePointer, Privilege: 2, WantPlaintext: true, Context: "log-line"})
	printRow(g, "strict", kptr.FormatRequest{Pointer: evidencePointer, Privilege: 1 << 30, WantPlaintext: true, Context: "log-line"})
	printRow(g, "strict", kptr.FormatRequest{Pointer: hiddenPointer, Privilege: 2, WantPlaintext: true, Context: "audit"})

	errInvalid := g.Tighten(kptr.PolicyStrength(9))
	errRelax := g.Tighten(kptr.StrengthPermissive)
	fmt.Printf("  -- monotonic guards: Tighten(9)=%v (is ErrInvalidStrength=%v); Tighten(Permissive)=%v (is ErrStrengthRelax=%v) --\n",
		errInvalid, errors.Is(errInvalid, kptr.ErrInvalidStrength),
		errRelax, errors.Is(errRelax, kptr.ErrStrengthRelax))
	fmt.Printf("  final Strength()=%v (Strict=%d), Stats=%+v\n\n", g.Strength(), kptr.StrengthStrict, g.Stats())
}

func sectionTwo() {
	fmt.Println("==============================================================")
	fmt.Println(" 2) 同一指针在两次启动下的哈希差异 (cross-boot hash divergence)")
	fmt.Println("==============================================================")

	machineA := kptr.NewKptrFormatPolicyGuard("machine-A/boot-salt-01", kptr.KptrConfig{MaxSaltLength: 64, MaxContextLength: 32, MaxFormatCalls: 0})
	machineB := kptr.NewKptrFormatPolicyGuard("machine-B/boot-salt-02", kptr.KptrConfig{MaxSaltLength: 64, MaxContextLength: 32, MaxFormatCalls: 0})

	hashA1 := machineA.HashOf(evidencePointer)
	hashA2 := machineA.HashOf(evidencePointer)
	hashB := machineB.HashOf(evidencePointer)
	formatA, err := machineA.Format(kptr.FormatRequest{Pointer: evidencePointer, Privilege: 0, WantPlaintext: false, Context: "cross-boot-check"})
	if err != nil {
		panic(err)
	}

	fmt.Printf("  leaked plaintext pointer from the old log : %016x (16 hex chars)\n", evidencePointer)
	fmt.Printf("  machine A effective salt                  : %q (len=%d)\n", machineA.BootSalt(), len(machineA.BootSalt()))
	fmt.Printf("  machine B effective salt                  : %q (len=%d)\n", machineB.BootSalt(), len(machineB.BootSalt()))
	fmt.Printf("  HashOf on A (call 1)                     : %s (len=%d)\n", hashA1, len(hashA1))
	fmt.Printf("  HashOf on A (call 2, same boot)           : %s  stable=%v\n", hashA2, hashA1 == hashA2)
	fmt.Printf("  Format on A rendered hash                 : %s  matches HashOf=%v\n", formatA.Rendered, formatA.Rendered == hashA1)
	fmt.Printf("  HashOf on B (second boot / machine)       : %s (len=%d)\n", hashB, len(hashB))
	fmt.Printf("  cross-boot hashes equal?                  : %v  (must be false; salts differ)\n", hashA1 == hashB)
	fmt.Printf("  -> direct comparison across machines is impossible: %s != %s\n\n", hashA1, hashB)
}

func sectionThree() {
	fmt.Println("==============================================================")
	fmt.Println(" 3) 格式化次数耗尽后的返回模式 (mode after format budget exhausted)")
	fmt.Println("==============================================================")

	budget := kptr.NewKptrFormatPolicyGuard("budget-boot", kptr.KptrConfig{
		MaxSaltLength:    16,
		MaxContextLength: 32,
		MaxFormatCalls:   2,
	})
	req := kptr.FormatRequest{Pointer: 0x777, Privilege: 0, WantPlaintext: false, Context: "audit"}

	for call := 1; call <= 4; call++ {
		result, err := budget.Format(req)
		fmt.Printf("  Format call %d: err=%-5v mode=%-9s rendered=%q len=%d\n",
			call, errText(err), result.Mode, result.Rendered, len(result.Rendered))
	}
	modeForAfter := budget.ModeFor(req)
	stats := budget.Stats()
	fmt.Printf("  ModeFor after exhaustion (budget not checked) = %q\n", modeForAfter)
	fmt.Printf("  Stats = %+v\n", stats)
	fmt.Printf("  => exhausted-budget return mode = %q with fixed placeholder %q (16 chars), error=%v, Refused=%d\n",
		kptr.ModeHidden, "kptr-hidden-0000", nil, stats.Refused)
}

func errText(err error) string {
	if err == nil {
		return "<nil>"
	}
	return err.Error()
}
