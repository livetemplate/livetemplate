package livetemplate

import (
	"bytes"
	"fmt"
	"testing"
)

// BenchmarkSessionStore has the usual calls to the two stores of core: a save on one page, a
// save on two pages in turns, and a load. It uses a real Redis.
func BenchmarkSessionStore(b *testing.B) {
	pages := [2]string{pageID("bench", "", "/a"), pageID("bench", "", "/b")}
	for _, kind := range []string{"memory", "redis"} {
		b.Run(kind, func(b *testing.B) {
			var store SessionStore = NewMemorySessionStore()
			if kind == "redis" {
				store = NewRedisSessionStore(getTestRedisClient(b))
			}
			for _, size := range []int{100, 8 << 10} {
				data := fmt.Appendf(nil, `{"Text":"%s"}`, bytes.Repeat([]byte("x"), size))
				var versions [2]int64
				save := func(b *testing.B, page int) {
					version := newVersion(versions[page])
					if saved, err := store.Set(b.Context(), "bench", pages[page], data, versions[page], version); !saved || err != nil {
						b.Fatal(saved, err)
					}
					versions[page] = version
				}
				for i := range 100 {
					save(b, i%2)
				}
				b.Run(fmt.Sprintf("save/%dB", size), func(b *testing.B) {
					for b.Loop() {
						save(b, 0)
					}
				})
				b.Run(fmt.Sprintf("save-turns/%dB", size), func(b *testing.B) {
					for i := 0; b.Loop(); i++ {
						save(b, i%2)
					}
				})
				b.Run(fmt.Sprintf("load/%dB", size), func(b *testing.B) {
					for b.Loop() {
						if _, version, err := store.Get(b.Context(), "bench", pages[0]); version == 0 || err != nil {
							b.Fatal(version, err)
						}
					}
				})
				if err := store.Delete(b.Context(), "bench"); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
