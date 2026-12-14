package rag

import (
	"crypto/sha256"
	"sync"
)

// Храним только векторы запросов для одной модели. Поиск по актуальной базе
// выполняется всегда. Лимит 128 векторов по 4096 float32 занимает около 2 МиБ.
const maxVectors = 128

type vectorCache struct {
	mu      sync.Mutex
	entries map[[32]byte][]float32
	order   [maxVectors][32]byte
	next    int
}

func (c *vectorCache) get(query string) []float32 {
	key := sha256.Sum256([]byte(query))
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.entries[key]
}

func (c *vectorCache) put(query string, vector []float32) {
	key := sha256.Sum256([]byte(query))
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[[32]byte][]float32)
	}
	if _, present := c.entries[key]; present {
		return
	}
	if len(c.entries) == maxVectors {
		delete(c.entries, c.order[c.next])
	}
	c.order[c.next] = key
	c.next = (c.next + 1) % maxVectors
	c.entries[key] = vector
}
