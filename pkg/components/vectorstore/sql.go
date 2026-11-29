package vectorstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/components/document"
)

type SQLStore struct {
	db        *sql.DB
	dialect   string
	namespace string
}

func NewSQLStore(db *sql.DB, dialect, namespace string) *SQLStore {
	if namespace == "" {
		namespace = "default"
	}
	return &SQLStore{db: db, dialect: strings.ToLower(dialect), namespace: namespace}
}

func (s *SQLStore) Migrate(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS agent_vectors (
			namespace VARCHAR(128) NOT NULL,
			document_id VARCHAR(256) NOT NULL,
			vector_json TEXT NOT NULL,
			document_json TEXT NOT NULL,
			created_at BIGINT NOT NULL,
			PRIMARY KEY (namespace, document_id)
		)`)
	return err
}

func (s *SQLStore) Add(ctx context.Context, vectors [][]float32, documents []document.Document) error {
	if len(vectors) != len(documents) {
		return errors.New("vector and document counts do not match")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	insertSQL := `
		INSERT INTO agent_vectors (namespace, document_id, vector_json, document_json, created_at)
		VALUES (?, ?, ?, ?, ?)`
	switch s.dialect {
	case "sqlite":
		insertSQL = `
			INSERT OR IGNORE INTO agent_vectors
			(namespace, document_id, vector_json, document_json, created_at)
			VALUES (?, ?, ?, ?, ?)`
	case "postgres":
		insertSQL += ` ON CONFLICT (namespace, document_id) DO NOTHING`
	default:
		insertSQL = `
			INSERT IGNORE INTO agent_vectors
			(namespace, document_id, vector_json, document_json, created_at)
			VALUES (?, ?, ?, ?, ?)`
	}
	insertStatement, err := tx.PrepareContext(ctx, s.query(insertSQL))
	if err != nil {
		return err
	}
	defer insertStatement.Close()
	now := time.Now().UnixMilli()
	for index, vector := range vectors {
		documentJSON, err := json.Marshal(documents[index])
		if err != nil {
			return err
		}
		vectorJSON, err := json.Marshal(vector)
		if err != nil {
			return err
		}
		if _, err := insertStatement.ExecContext(
			ctx, s.namespace, documents[index].ID, string(vectorJSON), string(documentJSON), now,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *SQLStore) SimilaritySearch(
	ctx context.Context,
	query []float32,
	limit int,
) ([]SearchResult, error) {
	if limit <= 0 {
		limit = 5
	}
	rows, err := s.db.QueryContext(ctx, s.query(`
		SELECT vector_json, document_json FROM agent_vectors WHERE namespace = ?`), s.namespace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	results := make([]SearchResult, 0)
	for rows.Next() {
		var vectorJSON, documentJSON string
		if err := rows.Scan(&vectorJSON, &documentJSON); err != nil {
			return nil, err
		}
		var vector []float32
		if err := json.Unmarshal([]byte(vectorJSON), &vector); err != nil {
			continue
		}
		if len(vector) != len(query) {
			continue
		}
		var item document.Document
		if err := json.Unmarshal([]byte(documentJSON), &item); err != nil {
			continue
		}
		results = append(results, SearchResult{
			Document: item,
			Score:    cosineSimilarity(query, vector),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		return results[i].Document.ID < results[j].Document.ID
	})
	if len(results) > limit {
		results = results[:limit]
	}
	return results, nil
}

func (s *SQLStore) query(query string) string {
	if s.dialect != "postgres" {
		return query
	}
	var builder strings.Builder
	index := 1
	for _, character := range query {
		if character == '?' {
			builder.WriteByte('$')
			builder.WriteString(strconv.Itoa(index))
			index++
			continue
		}
		builder.WriteRune(character)
	}
	return builder.String()
}
