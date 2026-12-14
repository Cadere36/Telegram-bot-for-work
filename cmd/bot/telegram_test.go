package main

import (
	"bytes"
	"net/url"
	"strings"
	"testing"
)

func TestRedactingWriter(t *testing.T) {
	const token = "12345:example-token"
	var out bytes.Buffer
	writer := redactingWriter{out: &out, token: token}
	msg := "Get https://api.telegram.org/bot" + token + "/getUpdates " + url.QueryEscape(token) + ": unexpected EOF"
	n, err := writer.Write([]byte(msg))
	if err != nil || n != len(msg) || strings.Contains(out.String(), "example-token") || !strings.Contains(out.String(), "unexpected EOF") {
		t.Fatal("лог должен скрывать токен и сохранять причину ошибки")
	}
}
