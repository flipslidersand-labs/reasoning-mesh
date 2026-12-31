# reasoning-mesh

[![CI](https://github.com/flipslidersand-labs/reasoning-mesh/actions/workflows/knowledge-ingest.yml/badge.svg)](https://github.com/flipslidersand-labs/reasoning-mesh/actions/workflows/knowledge-ingest.yml)
![coverage floor](https://img.shields.io/badge/coverage%20floor-40%25-blue)

Release type: `service`

Software Engineering Experience Memory — multi-model LLM orchestration with knowledge accumulation from development outcomes.

Routes engineering tasks to specialized LLM adapters, retrieves relevant past experience via RAG, and continuously learns from CI outcomes.

ソフトウェアエンジニアリング経験メモリ — 開発成果から知識を蓄積するマルチモデル LLM オーケストレーションシステムです。

エンジニアリングタスクを専門の LLM アダプターへルーティングし、RAG で関連する過去の経験を取得しながら、CI の結果から継続的に学習します。

## Status / 現状

- Updated: 2026-12-27 / 更新日: 2026-12-27
- Stage: the server and CLI are implemented for Ollama; the server can also use llama-server, but `llmo eval` cannot yet. Knowledge ingest from CI failed in the runs checked up to 2026-12-12. / 段階: サーバーと CLI は Ollama 向けに実装済み。サーバーは llama-server も選べるが、`llmo eval` は未対応。CI からの知識の取り込みは、2026-12-12 までの確かめた実行で失敗している
- Next: find and fix the CI ingest failure, then add llama-server support to `llmo eval` (#220) / 次にやること: CI からの取り込みの失敗の原因を直し、`llmo eval` を llama-server に対応させる(#220)

## Analysis / 分析

- [Analysis](docs/analysis.md) (Japanese): guidelines for changes, assessment, and improvements / 改修の指針・観点別の評価・改善点
- [Metrics](docs/metrics.csv): weekly commits, pull requests, and issues / 週ごとのコミット・PR・Issue など

## Architecture / アーキテクチャ

```text
llmo CLI / CI trigger
       │
       ▼
  orch server (POST /v1/infer)
       │
       ├─ router → classifies task type (debugging/testing/architecture/implementation)
       │
       ├─ knowledge retriever ← Qdrant (rm_knowledge)
       │      └─ embedder (e5-mistral)
       │
       └─ model adapters
              ├─ qwen2.5:7b  — debugging / testing / default
              ├─ ornith:9b   — implementation
              └─ claude      — architecture (optional, needs ANTHROPIC_API_KEY)
```

## Prerequisites / 前提条件

| Service / サービス | Role / 役割 | Example endpoint |
| --- | --- | --- |
| Ollama with `qwen2.5:7b` + `ornith:9b` (default; to be removed / 撤去予定) | LLM inference / LLM 推論 | `http://GPU_HOST:11434` |
| llama-server (llama.cpp, OpenAI-compatible API; set `provider: llamacpp`) | LLM inference (replaces Ollama) / LLM 推論(Ollama の後継) | `http://GPU_HOST:8080` |
| Qdrant | Vector store / ベクトルストア | `http://QDRANT_HOST:6333` |
| Embedding service (e5-mistral, port 9092) | Text embeddings / テキスト埋め込み | `http://EMBED_HOST:9092` |

## Setup / セットアップ

```bash
git clone https://github.com/flipslidersand-labs/reasoning-mesh
cd reasoning-mesh
go build ./...
cp config/config.yaml.example config/config.yaml
# Edit config/config.yaml with your endpoints
```

## Running / 起動

```bash
LLMO_ORCH_TOKEN=your-secret ./orch --config config/config.yaml
curl http://localhost:8765/v1/health
```

## CLI usage / CLI の使い方

```bash
go build -o llmo ./cmd/llmo
./llmo ask --server http://localhost:8765 --task "Fix the nil pointer panic in user.go:42"
./llmo ingest --commit HEAD
./llmo eval --models qwen2.5:7b,ornith:9b --conditions all
./llmo bench results/
```

## Eval conditions / 評価条件

| Condition / 条件 | Description / 説明 |
| --- | --- |
| `no-rag` | Model only, no retrieval / モデルのみ、検索なし |
| `cosine` | Top-K by cosine similarity / コサイン類似度による Top-K |
| `score` | Composite scorer (recency + usage + task-type boost) / 複合スコアリング |
| `compressed` | Score retrieval + context compression / スコア検索 + コンテキスト圧縮 |

## Response style prompt / 回答スタイル文

EN:
- Production (`/v1/route`, `/v1/infer`, `llmo ask`) uses the same response-style text as eval. It is defined once in `internal/prompt` (`ResponseStyle`) and prepended to the user prompt in `Router.Generate`.
- It is not sent via Ollama's `system` field, because that can override the `SYSTEM` directive in a Modelfile.
- Eval prompts are byte-for-byte unchanged, so eval baselines do not need to be refreshed (see `TestBuildPrompt_NoRAG_IsStylePlusPrompt`).
- The effect of the style text on production answers has not been measured yet.

JA:
- 本番(`/v1/route`・`/v1/infer`・`llmo ask`)も eval と同じ回答スタイル文を使います。定義は `internal/prompt` の `ResponseStyle` の 1 か所で、`Router.Generate` でユーザープロンプトの先頭に付けます。
- Ollama の `system` 欄は Modelfile の `SYSTEM` を上書きしうるため使いません。
- eval に送るプロンプトはバイト単位で不変なので、ベースラインの更新は不要です(根拠: `TestBuildPrompt_NoRAG_IsStylePlusPrompt`)。
- 本番の回答への効果は未計測です。

## CI — automatic knowledge ingest / 自動ナレッジ取り込み

Set in your GitHub repository / GitHub リポジトリに設定:
- `LLMO_TRIGGER_URL` — public URL of the orch server / orch サーバーの公開 URL
- `LLMO_TRIGGER_TOKEN` — token for `POST /v1/trigger` / `POST /v1/trigger` 用トークン
- `LLMO_FEEDBACK_TOKEN` (optional / 任意) — token for `POST /v1/feedback`; if unset, `LLMO_TRIGGER_TOKEN` is used / `POST /v1/feedback` 用トークン。未設定なら `LLMO_TRIGGER_TOKEN` を使用

On every push to `main`, diffs and CI logs are ingested into Qdrant automatically.
`main` へのプッシュのたびに、差分と CI ログが自動的に Qdrant へ取り込まれます。

## Development / 開発

```bash
go test ./...
golangci-lint run
go build ./...
```

## License

MIT


## 設計判断 / Architecture decisions

[ADR 一覧](docs/adr/README.md) — 設計判断、根拠資料、未決定事項。
