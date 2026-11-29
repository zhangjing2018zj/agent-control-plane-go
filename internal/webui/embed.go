// Package webui 通过 go:embed 将前端页面打进二进制，避免单独部署静态资源。
package webui

import _ "embed"

//go:embed index.html
var indexHTML []byte

// Index 返回内嵌的首页 HTML 字节，供 HTTP 根路径直接写出。
func Index() []byte {
	return indexHTML
}
