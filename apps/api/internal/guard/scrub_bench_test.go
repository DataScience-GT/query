// ports: packages/api/src/.internal-tests/resilience.test.ts (1. Zalgo Character Abuse and Regex Performance Limits, as a benchmark)
package guard

import (
	"strings"
	"testing"
)

// The same inputs, byte for byte, as the TypeScript scrub was timed on (best of 5
// per input, from packages/api/src/trpc.ts at commit 10fe2186, by
// testdata/bench-scrub.mjs, which lives in that commit only). The 12 MiB ones are
// the size of a Devpost export.
const (
	benchProse = "Our project, SmartRoute, picks the class where loss<threshold, then retrains: see https://github.com/team/smartroute for the demo. " +
		"It uses vector<int> buffers and a<b comparisons, built with Python, TensorFlow and React. We trained the model on 12,000 labelled examples (Q&A pairs) " +
		"and measured the F1 score at 0.91. Features: live routing, offline mode, and a dashboard. Team: four students from Georgia Tech. "
	benchUnicode = "Équipe « Ünïcode » ☕ 研究 — projet: décrire a<b et vector<int> avec des emoji 🚀🔥 et des accents éàü. 数据科学 学生 项目: 描述。 "
)

func repeatTo(s string, n int) string { return strings.Repeat(s, n/len(s)+1)[:n] }

func benchInputs() []struct{ name, s string } {
	const mib12, cap100k = 12 << 20, 100 << 10
	return []struct{ name, s string }{
		{"devpost-12MiB", repeatTo(benchProse, mib12)},
		{"devpost-unicode-12MiB", repeatTo(benchUnicode, mib12)},
		{"plain-12MiB", strings.Repeat("b", mib12)},
		{"markup-at-the-end-12MiB", strings.Repeat("b", mib12) + "<script>"},
		{"zalgo-5000", "A" + strings.Repeat("́", 5000)},
		{"b-15000", strings.Repeat("b", 15000)},
		{"open-tags-and-a-distant-gt-100KiB", repeatTo("<a", cap100k) + ">"},
		{"open-tags-no-gt-100KiB", repeatTo("<a", cap100k)},
		{"lt-dense-no-gt-100KiB", repeatTo("a<b c<d ", cap100k)},
		{"spaces-after-lt-100KiB", "<" + strings.Repeat(" ", cap100k) + "x"},
	}
}

// BenchmarkScrub is the whole scrub of a message holding the string, which is
// what a request pays. The message here is a dynamic one, whose reflection
// costs a few microseconds a call that a generated message does not.
func BenchmarkScrub(b *testing.B) {
	for _, c := range benchInputs() {
		m := text(c.s)
		b.Run(c.name, func(b *testing.B) {
			b.SetBytes(int64(len(c.s)))
			for b.Loop() {
				_ = Scrub(m)
			}
		})
	}
}

// BenchmarkDangerous is the scan of the string alone, the number to set beside
// the TypeScript scan of the same string.
func BenchmarkDangerous(b *testing.B) {
	for _, c := range benchInputs() {
		b.Run(c.name, func(b *testing.B) {
			b.SetBytes(int64(len(c.s)))
			for b.Loop() {
				_ = dangerous(c.s)
			}
		})
	}
}
