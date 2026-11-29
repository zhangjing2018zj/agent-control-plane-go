// Package document 提供与供应商无关的文档模型与加载器。
package document

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Document 是检索/切分流水线中的基本文档单元。
type Document struct {
	ID       string            `json:"id"`
	Content  string            `json:"content"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

// Title 读取 metadata["title"]。
func (d Document) Title() string {
	return d.Metadata["title"]
}

// Source 读取 metadata["source"]。
func (d Document) Source() string {
	return d.Metadata["source"]
}

// Loader 抽象文档加载来源。
type Loader interface {
	Load(context.Context) ([]Document, error)
}

// MarkdownLoader 递归加载目录下的 Markdown 文件。
type MarkdownLoader struct {
	Root      string
	MaxBytes  int64
	SkipNames map[string]struct{}
}

// Load 扫描 Root，跳过常见无关目录，返回带相对路径元数据的文档列表。
func (l MarkdownLoader) Load(ctx context.Context) ([]Document, error) {
	root := filepath.Clean(strings.TrimSpace(l.Root))
	if root == "" {
		return nil, errors.New("markdown loader root is required")
	}
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("stat markdown root: %w", err)
	}
	if !info.IsDir() {
		return nil, errors.New("markdown loader root must be a directory")
	}
	absoluteRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	maxBytes := l.MaxBytes
	if maxBytes <= 0 {
		maxBytes = 1 << 20
	}
	skipNames := l.SkipNames
	if skipNames == nil {
		skipNames = map[string]struct{}{
			".git":         {},
			".codex-work":  {},
			"node_modules": {},
			"dist":         {},
		}
	}
	documents := make([]Document, 0)
	err = filepath.WalkDir(absoluteRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			if _, skip := skipNames[entry.Name()]; skip {
				return filepath.SkipDir
			}
			return nil
		}
		extension := strings.ToLower(filepath.Ext(path))
		if extension != ".md" && extension != ".mdx" {
			return nil
		}
		info, err := entry.Info()
		if err != nil || info.Size() > maxBytes {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		relative, err := filepath.Rel(absoluteRoot, path)
		if err != nil {
			return nil
		}
		relative = filepath.ToSlash(relative)
		content := strings.TrimSpace(string(data))
		documents = append(documents, Document{
			ID:      relative,
			Content: content,
			Metadata: map[string]string{
				"source": relative,
				"title":  MarkdownTitle(content, filepath.Base(relative)),
			},
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("load markdown documents: %w", err)
	}
	return documents, nil
}

func MarkdownTitle(content, fallback string) string {
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			if title := strings.TrimSpace(strings.TrimLeft(trimmed, "#")); title != "" {
				return title
			}
		}
	}
	return fallback
}
