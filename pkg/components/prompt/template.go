// Package prompt 提供可复用的提示词模板渲染。
package prompt

import (
	"bytes"
	"fmt"
	"text/template"
)

// Template 包装 text/template，缺键时报错，避免静默漏填。
type Template struct {
	raw string
}

// New 创建提示词模板。
func New(raw string) Template {
	return Template{raw: raw}
}

// Raw 返回原始模板字符串。
func (t Template) Raw() string {
	return t.raw
}

// Format 用 values 渲染模板。
func (t Template) Format(values map[string]any) (string, error) {
	parsed, err := template.New("prompt").Option("missingkey=error").Parse(t.raw)
	if err != nil {
		return "", fmt.Errorf("parse prompt template: %w", err)
	}
	var output bytes.Buffer
	if err := parsed.Execute(&output, values); err != nil {
		return "", fmt.Errorf("render prompt template: %w", err)
	}
	return output.String(), nil
}
