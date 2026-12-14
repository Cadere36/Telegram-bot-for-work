package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/lib/pq"
)

// ID стабилен внутри одной версии загруженного документа.
type ChunkResult struct {
	ID           int64
	Source, Text string
}

// TextQuery содержит слова, а не выражение на языке tsquery.
// SourcePrefix ограничивает поиск семейством документов, если задан.
type TextQuery struct {
	Phrase, SourcePrefix string
	Point                int
}

// SearchText делает один запрос даже для нескольких подсказок справочника.
// Первые места каждой подсказки идут раньше вторых. Значения из справочника
// передаются параметрами, никогда не интерполируются в SQL.
func (s *Store) SearchText(ctx context.Context, queries []TextQuery, limit int) ([]ChunkResult, error) {
	if len(queries) == 0 || limit < 1 {
		return nil, nil
	}
	words, sources := make([]string, len(queries)), make([]string, len(queries))
	points := make([]int64, len(queries))
	for i, q := range queries {
		points[i] = int64(q.Point)
		words[i], sources[i] = q.Phrase, q.SourcePrefix
	}
	return s.chunks(ctx, `
 WITH candidates AS (
  SELECT q.pos, hit.id, row_number() OVER (PARTITION BY q.pos ORDER BY hit.score DESC, hit.id) AS rn
  FROM unnest($1::text[], $2::text[], $4::bigint[]) WITH ORDINALITY AS q(phrase, prefix, point, pos)
  CROSS JOIN LATERAL (
   SELECT c.id, ts_rank_cd(to_tsvector('russian', c.chunk_text),plainto_tsquery('russian',q.phrase)) AS score
   FROM document_chunks c JOIN documents d ON d.id=c.document_id
   WHERE to_tsvector('russian', c.chunk_text) @@ plainto_tsquery('russian',q.phrase)
    AND (q.prefix='' OR starts_with(lower(d.title),lower(q.prefix)))
    AND (q.point=0 OR c.chunk_text ~ ('(^|: |'||chr(10)||')'||q.point||'[.] '))
   ORDER BY score DESC, c.id LIMIT $3
  ) hit
 ), nearest AS MATERIALIZED (
  SELECT id, min((rn-1)*cardinality($1::text[]) + pos) AS priority FROM candidates
  GROUP BY id ORDER BY priority, id LIMIT $3
 )`+loadHits, pq.Array(words), pq.Array(sources), limit, pq.Array(points))
}

func (s *Store) SearchChunks(ctx context.Context, vector []float32, limit int) ([]ChunkResult, error) {
	return s.chunks(ctx, `
 WITH ranked AS (
  SELECT id, embedding <=> $1::vector AS distance,
   row_number() OVER (PARTITION BY document_id ORDER BY embedding <=> $1::vector, id) AS rn
  FROM document_chunks WHERE embedding IS NOT NULL
 ), nearest AS MATERIALIZED (
  SELECT id, distance AS priority FROM ranked WHERE rn <= 4
  ORDER BY distance, id LIMIT $2
 )`+loadHits, vectorLiteral(vector), limit)
}

// Одинаковые заголовки и продолжения для всех способов поиска.
// Для обрезанного заголовка читаем строку перед фрагментом в том же документе.
const loadHits = `
 SELECT c.id, d.title, c.chunk_text,
  CASE WHEN right(rtrim(c.chunk_text, E' \t\r\n'),1) IN (':',';') THEN (
    SELECT n.chunk_text FROM document_chunks n WHERE n.document_id=c.document_id AND n.id>c.id ORDER BY n.id LIMIT 1
  ) END,
  CASE WHEN starts_with(c.chunk_text,'Контекст: ') AND strpos(split_part(c.chunk_text, E'\n',1),'…')>0 THEN (
    SELECT p.chunk_text FROM document_chunks p WHERE p.document_id=c.document_id AND p.id<c.id ORDER BY p.id DESC LIMIT 1
  ) END,
  CASE WHEN starts_with(d.title, 'СП 484.13130 ') THEN (
    SELECT h.chunk_text FROM document_chunks h WHERE h.document_id=c.document_id ORDER BY h.id LIMIT 1
  ) END
 FROM nearest JOIN document_chunks c ON c.id=nearest.id JOIN documents d ON d.id=c.document_id
 ORDER BY nearest.priority, nearest.id`

func (s *Store) chunks(ctx context.Context, query string, args ...any) ([]ChunkResult, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("поиск фрагментов: %w", err)
	}
	defer rows.Close()
	var hits []ChunkResult
	for rows.Next() {
		var hit ChunkResult
		var next, prev, header sql.NullString
		if err := rows.Scan(&hit.ID, &hit.Source, &hit.Text, &next, &prev, &header); err != nil {
			return nil, err
		}
		if strings.HasPrefix(hit.Source, "СП 484.13130 ") && strings.Contains(header.String, "СП 484.1311500.2020.") {
			hit.Source = strings.Replace(hit.Source, "СП 484.13130 ", "СП 484.1311500.2020 ", 1)
		}
		hit.Text = restoreHeading(hit.Text, prev.String)
		if next.Valid {
			hit.Text += "\n" + next.String
		}
		hits = append(hits, hit)
	}
	return hits, rows.Err()
}

func restoreHeading(body, prev string) string {
	h, rest, ok := strings.Cut(body, "\n")
	if !ok || prev == "" || !strings.HasPrefix(h, "Контекст: ") || !strings.HasSuffix(h, "…") {
		return body
	}
	start := strings.LastIndex(h, " | ")
	if start < 0 {
		start = len("Контекст: ")
	} else {
		start += 3
	}
	prefix := strings.TrimSuffix(h[start:], "…")
	if len([]rune(prefix)) < 16 {
		return body
	}
	// Не склеиваем произвольные соседние абзацы. Нужен буквальный префикс.
	lines := strings.Split(prev, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, prefix) && !strings.HasSuffix(line, "…") {
			if i > 0 && strings.HasPrefix(strings.TrimSpace(lines[i-1]), "Примечания:") {
				line = strings.TrimSpace(lines[i-1]) + "\n" + line
			}
			return h[:start] + line + "\n" + rest
		}
	}
	return body
}
