package parser

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func BenchmarkParse(b *testing.B) {
	for name, line := range map[string]string{
		"plain": "[INFO] event 00000000 " + strings.Repeat("x", 977),
		"json":  `{"@level":"info","@message":"terraform_data.demo: Creating...","type":"apply_start","hook":{"action":"create","resource":{"addr":"terraform_data.demo"}}}`,
	} {
		b.Run(name, func(b *testing.B) {
			data := strings.Repeat(line+"\n", 1000)
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := Parse(strings.NewReader(data), func(Event) error { return nil }); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// Set TERRALYZE_BENCH_DIR to the directory produced by tools/load.py.
func BenchmarkFiles(b *testing.B) {
	dir := os.Getenv("TERRALYZE_BENCH_DIR")
	if dir == "" {
		b.Skip("no load files")
	}
	for _, size := range []int{1, 10, 50, 100} {
		b.Run(fmt.Sprintf("%dMB", size), func(b *testing.B) {
			f, err := os.Open(fmt.Sprintf("%s/unique-%d.log", dir, size))
			if err != nil {
				b.Fatal(err)
			}
			defer f.Close()
			b.SetBytes(int64(size) * 1000000)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := f.Seek(0, 0); err != nil {
					b.Fatal(err)
				}
				if err := Parse(f, func(Event) error { return nil }); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
