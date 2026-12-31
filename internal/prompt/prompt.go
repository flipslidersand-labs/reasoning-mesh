// Package prompt holds prompt fragments shared by the eval runner and the
// production inference path. It has no dependencies on other internal packages.
package prompt

// ResponseStyle is prepended to every prompt sent to the model. It targets the
// Type C (code-only output) and Type A (missing Japanese explanation for
// English technical terms) failure patterns documented in
// docs/ornith-improvement.md.
//
// It is prepended to the user prompt rather than sent as a system message,
// because Ollama's system field can override a Modelfile SYSTEM directive.
const ResponseStyle = `コードを含む回答は、必ず日本語の説明を先に書き、その後にコードを示すこと。
goroutine, channel, lifetime, borrow, interface のような技術用語は英語のまま使い、
可能であれば対応する日本語の説明（例: interface（インターフェース））も併記すること。

`

// WithResponseStyle returns p with ResponseStyle prepended.
func WithResponseStyle(p string) string {
	return ResponseStyle + p
}
