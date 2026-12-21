package goshard_test

import (
	"fmt"
	"math/rand"
	"sync"
	"testing"

	"github.com/darxnet/goshard"
)

var counts = []int{10, 1_000, 10_000, 1_000_000}

func prepareKeys(b *testing.B) []int {
	b.Helper()

	keys := make([]int, max(b.N, 1_000_000))
	for i := range keys {
		keys[i] = i
	}

	r := rand.New(rand.NewSource(42))
	r.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })

	return keys
}

// BenchmarkWriteReadDeleteCycle measures the combined cost of Store + Load +
// Delete in a single goroutine iteration. Operations are sequential within
// each worker; parallelism comes solely from b.RunParallel.
// This avoids the goroutine-scheduling and closure-allocation noise that
// nested `go func()` launches would introduce into the measurement.
func BenchmarkWriteReadDeleteCycle(b *testing.B) {
	keys := prepareKeys(b)

	b.Run("goshardMap", func(b *testing.B) {
		var m goshard.Map[int, int]
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			i := 0
			for pb.Next() {
				key := keys[i%len(keys)]
				i++
				m.Store(key, key)
				_, _ = m.Load(key)
				m.Delete(key)
			}
		})
	})

	b.Run("syncMap", func(b *testing.B) {
		var m sync.Map
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			i := 0
			for pb.Next() {
				key := keys[i%len(keys)]
				i++
				m.Store(key, key)
				_, _ = m.Load(key)
				m.Delete(key)
			}
		})
	})

	b.Run("mutexMap", func(b *testing.B) {
		m := make(map[int]int)
		var rw sync.RWMutex
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			i := 0
			for pb.Next() {
				key := keys[i%len(keys)]
				i++
				rw.Lock()
				m[key] = key
				rw.Unlock()
				rw.RLock()
				_ = m[key]
				rw.RUnlock()
				rw.Lock()
				delete(m, key)
				rw.Unlock()
			}
		})
	})
}

func BenchmarkStoreParallel(b *testing.B) {
	keys := prepareKeys(b)

	b.Run("goshardMap", func(b *testing.B) {
		m := goshard.NewMap[int, int](0)

		b.RunParallel(func(pb *testing.PB) {
			i := 0

			for pb.Next() {
				idx := i % len(keys)
				key := keys[idx]
				i++

				m.Store(key, key)
			}
		})
	})

	b.Run("syncMap", func(b *testing.B) {
		var m sync.Map

		b.RunParallel(func(pb *testing.PB) {
			i := 0

			for pb.Next() {
				idx := i % len(keys)
				key := keys[idx]
				i++

				m.Store(key, key)
			}
		})
	})

	b.Run("mutexMap", func(b *testing.B) {
		var m = make(map[int]int)
		var rw = sync.RWMutex{}

		b.RunParallel(func(pb *testing.PB) {
			i := 0

			for pb.Next() {
				idx := i % len(keys)
				key := keys[idx]
				i++

				rw.Lock()
				m[key] = key
				rw.Unlock()
			}
		})
	})
}

func BenchmarkDeleteManyParallel(b *testing.B) {
	keys := prepareKeys(b)

	for _, count := range counts {
		b.Run(fmt.Sprintf("Loop/n=%d", count), func(b *testing.B) {
			m := goshard.NewMap[int, int](0)
			b.ResetTimer()

			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					for _, k := range keys[:count] {
						m.Delete(k)
					}
				}
			})
		})

		b.Run(fmt.Sprintf("DeleteMany/n=%d", count), func(b *testing.B) {
			m := goshard.NewMap[int, int](0)
			b.ResetTimer()

			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					m.DeleteMany(keys[:count])
				}
			})
		})
	}
}

func benchmarkValueSize[V any](b *testing.B, size string) {
	b.Helper()

	for _, n := range []int{10, 10_000} {
		b.Run(fmt.Sprintf("All/%s/n=%d", size, n), func(b *testing.B) {
			var m goshard.Map[int, V]
			var v V
			for i := range n {
				m.Store(i, v)
			}

			b.ReportAllocs()
			for b.Loop() {
				for range m.All() {
				}
			}
		})
	}

	for _, n := range []int{11, 1_000} {
		b.Run(fmt.Sprintf("LoadAndDeleteMany/%s/n=%d", size, n), func(b *testing.B) {
			m := goshard.NewMap[int, V](0)
			keys := make([]int, n)
			for i := range keys {
				keys[i] = i
			}

			b.ReportAllocs()
			for b.Loop() {
				m.LoadAndDeleteMany(keys, func(int, V) {})
			}
		})
	}
}

func BenchmarkValueSize(b *testing.B) {
	benchmarkValueSize[value8](b, "8B")
	benchmarkValueSize[value48](b, "48B")
	benchmarkValueSize[value128](b, "128B")
	benchmarkValueSize[value504](b, "504B")
	benchmarkValueSize[value512](b, "512B")
	benchmarkValueSize[value1k](b, "1KiB")
	benchmarkValueSize[value8k](b, "8KiB")
}

// BenchmarkDeleteManyFreshGoroutine runs every call in a new goroutine, like
// a request handler would. A new goroutine starts with a small stack, so a
// large buffer inside DeleteMany would force the stack to grow on each call.
func BenchmarkDeleteManyFreshGoroutine(b *testing.B) {
	m := goshard.NewMap[int, int](0)
	keys := make([]int, 11)
	for i := range keys {
		keys[i] = i
	}

	b.ReportAllocs()
	var wg sync.WaitGroup
	for b.Loop() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.DeleteMany(keys)
		}()
		wg.Wait()
	}
}

func BenchmarkRangeParallel(b *testing.B) {
	for _, count := range counts {
		b.Run(fmt.Sprintf("goshardMap/n=%d", count), func(b *testing.B) {
			var m goshard.Map[int, int]
			for i := range count {
				m.Store(i, i)
			}
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				i := 0

				for pb.Next() {
					i++
					if i%2 == 0 {
						m.Store(i, i)
					} else {
						m.Range(func(k, v int) bool { return k == v })
					}
				}
			})
		})

		b.Run(fmt.Sprintf("syncMap/n=%d", count), func(b *testing.B) {
			var m sync.Map
			for i := range count {
				m.Store(i, i)
			}
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				i := 0

				for pb.Next() {
					i++
					if i%2 == 0 {
						m.Store(i, i)
					} else {
						m.Range(func(k, v any) bool { return k == v })
					}
				}
			})
		})
	}
}

func BenchmarkGobDecode(b *testing.B) {
	for _, n := range []int{1_000, 100_000} {
		src := goshard.NewMap[int, int](0)
		for i := range n {
			src.Store(i, i)
		}
		data, err := src.GobEncode()
		if err != nil {
			b.Fatal(err)
		}

		b.Run(fmt.Sprintf("Empty/n=%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				dst := goshard.NewMap[int, int](0)
				if err := dst.GobDecode(data); err != nil {
					b.Fatal(err)
				}
			}
		})

		b.Run(fmt.Sprintf("NonEmpty/n=%d", n), func(b *testing.B) {
			dst := goshard.NewMap[int, int](0)
			if err := dst.GobDecode(data); err != nil {
				b.Fatal(err)
			}

			b.ReportAllocs()
			for b.Loop() {
				if err := dst.GobDecode(data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkDeleteManyThreshold compares DeleteMany with a plain loop of
// Delete calls for key counts around the fewKeys limit, max(8, shards/4).
func BenchmarkDeleteManyThreshold(b *testing.B) {
	deleteLoop := func(m *goshard.Map[int, int], keys []int) {
		for _, k := range keys {
			m.Delete(k)
		}
	}
	deleteMany := func(m *goshard.Map[int, int], keys []int) {
		m.DeleteMany(keys)
	}

	for _, shards := range []int{1, 16, 128} {
		for _, n := range []int{4, 8, 16, 32, 64, 128} {
			b.Run(fmt.Sprintf("shards=%d/n=%d/Loop", shards, n), func(b *testing.B) {
				benchmarkStoreDelete(b, shards, n, deleteLoop)
			})
			b.Run(fmt.Sprintf("shards=%d/n=%d/DeleteMany", shards, n), func(b *testing.B) {
				benchmarkStoreDelete(b, shards, n, deleteMany)
			})
		}
	}
}

func benchmarkStoreDelete(b *testing.B, shards, n int, del func(*goshard.Map[int, int], []int)) {
	b.Helper()

	m := goshard.NewMap[int, int](shards)
	b.RunParallel(func(pb *testing.PB) {
		keys := rand.Perm(n)
		for pb.Next() {
			for _, k := range keys {
				m.Store(k, k)
			}
			del(m, keys)
		}
	})
}

// BenchmarkBulkLoad fills a fresh map with n keys, with and without Grow.
func BenchmarkBulkLoad(b *testing.B) {
	keys := prepareKeys(b)

	for _, n := range []int{10_000, 1_000_000} {
		for _, grow := range []bool{false, true} {
			b.Run(fmt.Sprintf("n=%d/grow=%v", n, grow), func(b *testing.B) {
				for b.Loop() {
					var m goshard.Map[int, int]
					if grow {
						m.Grow(n)
					}
					for _, k := range keys[:n] {
						m.Store(k, k)
					}
				}
			})
		}
	}
}

// BenchmarkDeleteFunc measures one TTL sweep over 100,000 entries whose
// values are expiry ticks 0-99: DeleteFunc against what callers wrote before
// it, All collecting the expired keys and then DeleteMany (which is also not
// atomic: a key refreshed in between is still deleted). The map is refilled
// outside the timer after every sweep.
func BenchmarkDeleteFunc(b *testing.B) {
	const n = 100_000

	fill := func(m *goshard.Map[int, int64]) {
		for i := range n {
			m.Store(i, int64(i%100))
		}
	}

	for _, percent := range []int64{1, 10, 50} {
		expired := func(_ int, v int64) bool { return v < percent }

		b.Run(fmt.Sprintf("expired=%d%%/DeleteFunc", percent), func(b *testing.B) {
			var m goshard.Map[int, int64]
			fill(&m)

			for b.Loop() {
				m.DeleteFunc(expired)

				b.StopTimer()
				fill(&m)
				b.StartTimer()
			}
		})

		b.Run(fmt.Sprintf("expired=%d%%/All+DeleteMany", percent), func(b *testing.B) {
			var m goshard.Map[int, int64]
			fill(&m)

			keys := make([]int, 0, n)
			for b.Loop() {
				keys = keys[:0]
				for k, v := range m.All() {
					if expired(k, v) {
						keys = append(keys, k)
					}
				}
				m.DeleteMany(keys)

				b.StopTimer()
				fill(&m)
				b.StartTimer()
			}
		})
	}
}
