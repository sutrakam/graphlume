// Copyright (c) 2019 Yasuhiro Matsumoto
// Copyright 2026 The GraphLume Authors
//
// This file is a modified version of github.com/mattn/go-pointer v0.0.1 and
// is distributed under that module's MIT License, whose full text is in the
// LICENSE file beside it.

// Package pointer is GraphLume's fork of github.com/mattn/go-pointer (MIT),
// wired in through a replace directive in GraphLume's go.mod.
//
// The C tree-sitter binding hands C code an opaque handle in place of a Go
// pointer (cgo forbids C from keeping Go pointers) and maps the handle back
// with Restore from its callbacks. Every parse saves, restores and releases a
// handle. The original keeps all handles in one map behind one lock, so
// parallel parse workers queue on it. Here the handles are spread over
// ShardCount maps, each with its own lock, chosen by the handle's address.
//
// The API and its behaviour are the original's: Save(nil) and Restore(nil)
// return nil, Unref(nil) does nothing, and a released handle restores to nil.
package pointer

// #include <stdlib.h>
import "C"

import (
	"sync"
	"unsafe"
)

// ShardCount is the number of independently locked maps handles spread over.
const ShardCount = 64

type shard struct {
	mu sync.RWMutex
	m  map[unsafe.Pointer]any
	// Pads each shard to its own cache lines, so two workers on
	// neighbouring shards do not contend for one line.
	_ [64]byte
}

var shards [ShardCount]shard

func init() {
	for i := range shards {
		shards[i].m = make(map[unsafe.Pointer]any)
	}
}

// shardFor picks a handle's shard. malloc aligns its results, so the low
// bits are dropped and the rest mixed (Fibonacci hashing) before the top six
// bits are taken.
func shardFor(p unsafe.Pointer) *shard {
	h := uint64(uintptr(p)>>4) * 0x9E3779B97F4A7C15
	return &shards[h>>58]
}

// Save stores v and returns a handle C code may keep. The handle is a real
// one-byte C allocation, so it is unique until Unref frees it.
func Save(v any) unsafe.Pointer {
	if v == nil {
		return nil
	}
	p := C.malloc(C.size_t(1))
	if p == nil {
		panic("pointer: malloc returned nil for a handle")
	}
	s := shardFor(p)
	s.mu.Lock()
	s.m[p] = v
	s.mu.Unlock()
	return p
}

// Restore returns the value saved under p, or nil when p is nil or released.
func Restore(p unsafe.Pointer) any {
	if p == nil {
		return nil
	}
	s := shardFor(p)
	s.mu.RLock()
	v := s.m[p]
	s.mu.RUnlock()
	return v
}

// Unref releases p: its value is dropped and the handle freed.
func Unref(p unsafe.Pointer) {
	if p == nil {
		return
	}
	s := shardFor(p)
	s.mu.Lock()
	delete(s.m, p)
	s.mu.Unlock()
	C.free(p)
}
