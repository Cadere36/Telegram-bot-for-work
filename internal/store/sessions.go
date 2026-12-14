package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const sessionsSchemaSQL = `
CREATE TABLE IF NOT EXISTS chat_sessions (
    id             BIGSERIAL PRIMARY KEY,
    chat_id        BIGINT NOT NULL,
    user_id        BIGINT NOT NULL,
    started_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_active_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    closed_at      TIMESTAMPTZ
);

-- в одном чате может быть только одна открытая сессия
CREATE UNIQUE INDEX IF NOT EXISTS chat_sessions_one_open_idx
    ON chat_sessions (chat_id) WHERE closed_at IS NULL;

CREATE TABLE IF NOT EXISTS session_messages (
    id                BIGSERIAL PRIMARY KEY,
    session_id        BIGINT NOT NULL REFERENCES chat_sessions(id) ON DELETE CASCADE,
    role              TEXT NOT NULL,
    text              TEXT NOT NULL,
    photo_file_id     TEXT,
    photo_description TEXT,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS session_messages_session_idx
    ON session_messages (session_id, id);
`

// SessionMessage — одно сообщение сессии (вопрос коллеги или ответ бота).
type SessionMessage struct {
	Role             string // "user" или "assistant"
	Text             string
	PhotoFileID      string // Telegram file_id, пусто если фото нет
	PhotoDescription string // текстовое описание фото (то, что видела модель)
	CreatedAt        time.Time
}

// StartSession открывает сессию для чата. Если открытая уже есть, возвращает её
// id и created=false.
func (s *Store) StartSession(ctx context.Context, chatID, userID int64) (id int64, created bool, err error) {
	err = s.db.QueryRowContext(ctx,
		`SELECT id FROM chat_sessions WHERE chat_id = $1 AND closed_at IS NULL`, chatID).Scan(&id)
	if err == nil {
		return id, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}
	err = s.db.QueryRowContext(ctx,
		`INSERT INTO chat_sessions (chat_id, user_id) VALUES ($1, $2) RETURNING id`,
		chatID, userID).Scan(&id)
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

// ActiveSession ищет открытую сессию чата. Если она молчала дольше idle,
// сессия закрывается, и возвращается expired=true.
func (s *Store) ActiveSession(ctx context.Context, chatID int64, idle time.Duration) (id int64, found, expired bool, err error) {
	var lastActive time.Time
	err = s.db.QueryRowContext(ctx,
		`SELECT id, last_active_at FROM chat_sessions WHERE chat_id = $1 AND closed_at IS NULL`,
		chatID).Scan(&id, &lastActive)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, false, nil
	}
	if err != nil {
		return 0, false, false, err
	}
	if time.Since(lastActive) > idle {
		if err := s.CloseSession(ctx, id); err != nil {
			return 0, false, false, err
		}
		return id, false, true, nil
	}
	return id, true, false, nil
}

// CloseSession закрывает сессию (повторное закрытие ничего не делает).
func (s *Store) CloseSession(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE chat_sessions SET closed_at = now() WHERE id = $1 AND closed_at IS NULL`, id)
	return err
}

// AddSessionTurn сохраняет обе реплики и время активности одним атомарным запросом.
func (s *Store) AddSessionTurn(ctx context.Context, sessionID int64, question, photoFileID, photoDescription, answer string) error {
	_, err := s.db.ExecContext(ctx, `
		WITH active AS (
			UPDATE chat_sessions SET last_active_at = now()
			WHERE id = $1 AND closed_at IS NULL RETURNING id
		)
		INSERT INTO session_messages (session_id, role, text, photo_file_id, photo_description)
		SELECT active.id, turn.role, turn.body, turn.file_id, turn.description
		FROM active CROSS JOIN (VALUES
			(1, 'user', $2::text, NULLIF($3, ''), NULLIF($4, '')),
			(2, 'assistant', $5::text, NULL, NULL)
		) AS turn(seq,role,body,file_id,description)
		ORDER BY turn.seq
	`, sessionID, question, photoFileID, photoDescription, answer)
	return err
}

// SessionMessages возвращает последние limit сообщений сессии
// в хронологическом порядке (старые первыми).
func (s *Store) SessionMessages(ctx context.Context, sessionID int64, limit int) ([]SessionMessage, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT role, text, COALESCE(photo_file_id, ''), COALESCE(photo_description, ''), created_at
		FROM (
			SELECT * FROM session_messages WHERE session_id = $1 ORDER BY id DESC LIMIT $2
		) t
		ORDER BY id
	`, sessionID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []SessionMessage
	for rows.Next() {
		var m SessionMessage
		if err := rows.Scan(&m.Role, &m.Text, &m.PhotoFileID, &m.PhotoDescription, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
