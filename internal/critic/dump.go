package critic

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// SaveCase сохраняет вопрос, фрагменты и ответ в dir/<время>.json — из этих
// файлов потом собирается тестовый набор для сравнения критиков.
func SaveCase(dir, question string, chunks []Chunk, answer string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(map[string]any{
		"id": time.Now().Format("20060102-150405"), "question": question, "chunks": chunks, "answer": answer,
	}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s.json", time.Now().Format("20060102-150405.000"))), data, 0o644)
}