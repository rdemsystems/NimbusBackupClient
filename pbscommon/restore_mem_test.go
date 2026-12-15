package pbscommon

import (
	"hash/maphash"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"
)

// Where the memory of a large restore goes (issue #180): the details, the
// lookups made from them, the records of the restored files with their path
// text, the list the details are put back from, and what the Go heap holds on
// top of all that before it collects (GC headroom). Like TestFileMetaMemory it
// runs only when SALVANZA_META_MEM is set; SALVANZA_META_MEM_N sets the number
// of entries (1,000,000 when unset):
//
//	SALVANZA_META_MEM=1 go test -run TestRestoreMemorySplit -v .

// osHeapPeak samples, while it runs, the heap the process holds from the
// system (what Windows counts as private memory, near enough) and the live
// heap objects.
type osHeapPeak struct {
	stop     chan struct{}
	wg       sync.WaitGroup
	sys, obj uint64
}

func startOSHeapPeak() *osHeapPeak {
	h := &osHeapPeak{stop: make(chan struct{})}
	h.sample()
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		t := time.NewTicker(5 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-h.stop:
				return
			case <-t.C:
				h.sample()
			}
		}
	}()
	return h
}

func (h *osHeapPeak) sample() {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	if v := ms.HeapSys - ms.HeapReleased; v > h.sys {
		h.sys = v
	}
	if ms.HeapAlloc > h.obj {
		h.obj = ms.HeapAlloc
	}
}

func (h *osHeapPeak) end() {
	close(h.stop)
	h.wg.Wait()
	h.sample()
}

// liveHeap is the heap in use once the garbage is collected.
func liveHeap() uint64 {
	runtime.GC()
	runtime.GC()
	return heapNow()
}

func mbOf(v uint64) float64 { return float64(v) / (1 << 20) }

// restoreMemStages is one restore's steps, in order, each returning what it
// keeps; split measures each with the garbage collected in between.
type restoreMemStage struct {
	name string
	run  func() any
	// drop, when set, lets go of what the stage keeps once the next one ran
	// (what lives only during the extraction).
	drop bool
}

func runRestoreMemStages(t *testing.T, label string, stages []restoreMemStage, split bool) (peakSys, peakObj uint64) {
	t.Helper()
	base := liveHeap()
	var kept []any
	var transient any
	h := startOSHeapPeak()
	start := time.Now()
	for _, s := range stages {
		// What lived only during the extraction is gone once it is over.
		transient = nil
		before := uint64(0)
		var sp *heapPeak
		if split {
			before = liveHeap()
			sp = startHeapPeak()
		}
		stepStart := time.Now()
		res := s.run()
		took := time.Since(stepStart)
		if s.drop {
			transient = res
		} else {
			kept = append(kept, res)
		}
		if split {
			peak := sp.end()
			after := liveHeap()
			t.Logf("MEM %-6s %-44s live +%7.1f MB  step peak +%7.1f MB  %v", label, s.name,
				float64(int64(after)-int64(before))/(1<<20), float64(int64(peak)-int64(before))/(1<<20), took.Round(time.Millisecond))
		}
	}
	took := time.Since(start)
	h.end()
	runtime.KeepAlive(kept)
	runtime.KeepAlive(transient)
	if !split {
		t.Logf("MEM %-6s whole restore: peak heap from the system %7.1f MB, peak heap objects %7.1f MB (above %0.1f MB at the start), %v",
			label, mbOf(h.sys-base), mbOf(h.obj-base), mbOf(base), took.Round(time.Millisecond))
	}
	return h.sys - base, h.obj - base
}

func TestRestoreMemorySplit(t *testing.T) {
	if os.Getenv(metaMemEnv) == "" {
		t.Skip("set " + metaMemEnv + "=1 to measure the memory of a large restore")
	}
	n := 1000000
	if v, err := strconv.Atoi(os.Getenv(metaMemEnv + "_N")); err == nil && v > 0 {
		n = v
	}
	src := windowsLikeMeta(n)
	blob, err := src.Serialize()
	if err != nil {
		t.Fatal(err)
	}
	src = nil
	gen := windowsLikeExtracted(n)
	t.Logf("MEM %d entries, blob %.1f MB, unsafe.Sizeof(PXARExtractedFile) %d, unsafe.Sizeof(FileMetaEntry) %d",
		n, mbOf(uint64(len(blob))), unsafe.Sizeof(PXARExtractedFile{}), unsafe.Sizeof(FileMetaEntry{}))

	// The passes that put the details back read every item (twice: streams,
	// times and attributes, then permissions); here without touching files.
	applyPasses := func(l *FileMetaList) any {
		for pass := 0; pass < 2; pass++ {
			n := 0
			if err := l.each(func(_ int, it FileMetaItem) bool {
				n += len(it.Path) + it.Entry.SDDLIdx
				return true
			}); err != nil {
				t.Fatal(err)
			}
			if n == 0 {
				t.Fatal("no items")
			}
		}
		return nil
	}

	// In memory, as build 1ca72463 kept everything (its map of the case names
	// included), and on disk.
	for _, onDisk := range []bool{false, true} {
		for _, split := range []bool{true, false} {
			label := "memory"
			if onDisk {
				label = "disk"
				spillAt(t, 100000, 100000)
			} else {
				spillAt(t, 1<<30, 1<<30)
			}
			var meta *BackupFileMeta
			var combined *CombinedBackupFileMeta
			var files RestoredFiles
			var list *ExtractedList
			stages := []restoreMemStage{
				{name: "details (decoded side-car)", run: func() any {
					m, err := decodeFileMetaBlob(blob, nil)
					if err != nil {
						t.Fatal(err)
					}
					combined, meta = m, m.Archives["C"]
					if meta.EntriesOnDisk() != onDisk {
						t.Fatalf("details on disk %v", meta.EntriesOnDisk())
					}
					return m
				}},
				{name: "lookups for the reader (links, EFS, case)", run: func() any {
					return []any{LinkInfoFor(meta), FileMetaInfoFor(meta), DirInitFor(meta)}
				}},
				{name: "case names while writing (Windows)", drop: true, run: func() any {
					if onDisk {
						// restoreNames.caseNames now: hashes of the names.
						seed := maphash.MakeSeed()
						m := make(map[uint64]uint64)
						for i := range gen {
							if !gen[i].IsDir {
								m[maphash.String(seed, strings.ToLower(gen[i].Path))] = maphash.String(seed, gen[i].Path)
							}
						}
						return m
					}
					// As before: every written file by lower case path.
					m := make(map[string]string)
					for i := range gen {
						if !gen[i].IsDir {
							p := string([]byte(gen[i].Path))
							m[strings.ToLower(p)] = p
						}
					}
					return m
				}},
				{name: "records of the restored files", run: func() any {
					// One at a time, as the extraction adds them, each with its
					// own path text.
					list = NewExtractedList()
					for i := range gen {
						f := gen[i]
						f.Path, f.ArchivePath = string([]byte(f.Path)), string([]byte(f.ArchivePath))
						list.Append(f)
					}
					if list.OnDisk() != onDisk {
						t.Fatalf("records on disk %v", list.OnDisk())
					}
					return list
				}},
				{name: "app: the list of all archives", run: func() any {
					if onDisk {
						files = RestoredSet{list}
						return nil
					}
					// Before: a copy of every archive's records in one slice.
					s, _ := list.Slice()
					var all []PXARExtractedFile
					all = append(all, s...)
					files = FileSlice(all)
					return all
				}},
				{name: "apply list (FileMetaList)", run: func() any {
					var l FileMetaList
					if err := l.AddFiles(meta, files); err != nil {
						t.Fatal(err)
					}
					if l.Len() != n {
						t.Fatalf("%d items, want %d", l.Len(), n)
					}
					return &l
				}},
				{name: "apply: two passes over the items", run: func() any {
					var l FileMetaList
					if err := l.AddFiles(meta, files); err != nil {
						t.Fatal(err)
					}
					return applyPasses(&l)
				}},
			}
			mode := "split"
			if !split {
				mode = "whole"
			}
			runRestoreMemStages(t, label+" "+mode, stages, split)
			_ = list.Close()
			_ = combined.Close()
			meta, files, list, combined = nil, nil, nil, nil
		}
	}
	runtime.KeepAlive(gen)
}

// The time the later passes of a restore take to read the list of a million
// restored files back from disk, and the details with it, compared with
// memory: what keeping them on disk adds to a restore.
func TestRestoreDiskReadTime(t *testing.T) {
	if os.Getenv(metaMemEnv) == "" {
		t.Skip("set " + metaMemEnv + "=1 to measure the time of reading a large restore's lists back")
	}
	n := 1000000
	if v, err := strconv.Atoi(os.Getenv(metaMemEnv + "_N")); err == nil && v > 0 {
		n = v
	}
	src := windowsLikeMeta(n)
	blob, err := src.Serialize()
	if err != nil {
		t.Fatal(err)
	}
	gen := windowsLikeExtracted(n)
	for _, onDisk := range []bool{false, true} {
		if onDisk {
			spillAt(t, 100000, 100000)
		} else {
			spillAt(t, 1<<30, 1<<30)
		}
		start := time.Now()
		m, err := decodeFileMetaBlob(blob, nil)
		if err != nil {
			t.Fatal(err)
		}
		decode := time.Since(start)
		start = time.Now()
		list := NewExtractedList()
		for i := range gen {
			list.Append(gen[i])
		}
		build := time.Since(start)
		start = time.Now()
		dirs := 0
		if err := list.Each(func(_ int, f *PXARExtractedFile) bool {
			if f.IsDir {
				dirs++
			}
			return true
		}); err != nil {
			t.Fatal(err)
		}
		pass := time.Since(start)
		start = time.Now()
		var l FileMetaList
		if err := l.AddFiles(m.Archives["C"], list); err != nil {
			t.Fatal(err)
		}
		items := 0
		if err := l.each(func(_ int, it FileMetaItem) bool { items++; return true }); err != nil {
			t.Fatal(err)
		}
		apply := time.Since(start)
		t.Logf("MEM time on disk %-5v decode details %v, add %d records %v, one pass over them %v, apply list and one pass over %d items %v",
			onDisk, decode.Round(time.Millisecond), n, build.Round(time.Millisecond), pass.Round(time.Millisecond), items, apply.Round(time.Millisecond))
		_ = list.Close()
		_ = m.Close()
	}
}
