package core

import (
	"crypto/sha1"
	"encoding/hex"
	"math"
	"sort"
	"time"
)

type Heap struct {
	Items    map[string]*HeapItem
	MaxItems int
}

func NewHeap(maxItems int) *Heap {
	return &Heap{Items: map[string]*HeapItem{}, MaxItems: maxItems}
}

func StableID(parts ...string) string {
	h := sha1.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

func (h *Heap) Put(item *HeapItem) {
	if item.ID == "" {
		item.ID = StableID(string(item.Type), item.Title, item.Text)
	}
	now := time.Now()
	if item.CreatedAt.IsZero() {
		item.CreatedAt = now
	}
	item.AccessAt = now
	h.Items[item.ID] = item
	h.evictIfNeeded()
}

func (h *Heap) Get(id string) *HeapItem {
	it := h.Items[id]
	if it != nil {
		it.AccessAt = time.Now()
	}
	return it
}

func (h *Heap) Len() int { return len(h.Items) }

func (h *Heap) evictIfNeeded() {
	if h.MaxItems <= 0 || len(h.Items) <= h.MaxItems {
		return
	}
	type kv struct {
		id    string
		score float64
	}
	now := time.Now()
	all := make([]kv, 0, len(h.Items))
	for id, it := range h.Items {
		age := now.Sub(it.AccessAt).Seconds()
		ageNorm := math.Tanh(age / 3600.0)
		score := 0.7*clamp01(it.Importance) + 0.3*(1.0-ageNorm)
		all = append(all, kv{id: id, score: score})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].score < all[j].score })
	over := len(h.Items) - h.MaxItems
	for i := 0; i < over && i < len(all); i++ {
		delete(h.Items, all[i].id)
	}
}

func clamp01(x float64) float64 {
	if x < 0 {
		return 0
	}
	if x > 1 {
		return 1
	}
	return x
}
