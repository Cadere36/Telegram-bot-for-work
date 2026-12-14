package rag

import (
	"strconv"
	"testing"
)

func TestVectorCache(t *testing.T) {
	var c vectorCache
	for i := 0; i <= maxVectors; i++ {
		key := strconv.Itoa(i)
		c.put(key, []float32{float32(i)})
		c.put(key, []float32{-1})
	}
	if c.get("0") != nil || c.get("1")[0] != 1 || len(c.entries) != maxVectors {
		t.Fatal("повтор запроса или вытеснение первого вектора")
	}
	c.put("п. 5.2", []float32{1})
	if c.get("п. 5.3") != nil {
		t.Fatal("разные пункты попали в один ключ")
	}
}
