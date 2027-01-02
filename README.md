# minimalistic-go-rag

A minimalistic RAG chat service in Go: llama.cpp, Qdrant and Docker Compose, nothing more.

Ask questions in natural language and get answers grounded in your own documents (company handbook, policies, product docs) from a small, self-hosted LLM. No external APIs, no data leaves your servers.

## How it works

```mermaid
flowchart LR
    U[Client] --> API[ragserver serve]
    API -- 1. embed question --> E[Embedding model<br/>llama.cpp]
    API -- 2. find similar chunks --> Q[(Qdrant)]
    API -- 3. question + chunks --> L[Chat model<br/>llama.cpp]
    I[ragserver ingest] -- chunk + embed --> E
    I -- store chunks --> Q
```

Everything runs from one Go binary, `ragserver`, with two subcommands:

| Command                     | What it does                                        | Runs                           |
|-----------------------------|-----------------------------------------------------|--------------------------------|
| `ragserver serve`           | HTTP server that answers chat questions             | Continuously, N replicas       |
| `ragserver ingest <folder>` | Reads documents, chunks, embeds, stores in Qdrant   | Once, then exits               |

1. **Ingest** (once, or whenever documents change): documents are split into chunks, embedded, and stored in Qdrant.
2. **Ask**: the question is embedded, the most similar chunks are retrieved, and both go to the chat model, which answers using only that context.

## Features

- One small Go binary (`serve` + `ingest`), standard library HTTP server
- Streaming answers via Server-Sent Events
- Sources returned with every answer
- Multilingual (German and English out of the box)
- Runs on CPU; GPU optional
- Stateless API: scale horizontally with replicas

## Requirements

- Docker and Docker Compose
- ~6 GB RAM for the default models
- Go 1.26+ (only for local development)

## Quick start

```bash
git clone https://github.com/<your-user>/minimalistic-go-rag.git
cd minimalistic-go-rag

# start everything (first run downloads the models, ~2 GB)
docker compose up -d

# put your documents (.md, .txt) in ./data, then index them
# (runs "ragserver ingest /data" once, then the container exits)
docker compose run --rm ingest

# ask a question
curl -N -X POST http://localhost:8080/api/chat \
  -H "Content-Type: application/json" \
  -d '{"message": "How many vacation days do I get?"}'
```

> PDFs and Word files: convert them to Markdown first, e.g. with [Docling](https://github.com/docling-project/docling): `docling handbook.pdf --to md --output data/`

### Running without Docker

Start the model servers and Qdrant with `docker-compose.dev.yml`, which makes them reachable from your machine, and point `ragserver` to them:

```bash
docker compose -f docker-compose.yml -f docker-compose.dev.yml up -d llm embed qdrant

export LLM_URL=http://localhost:8081/v1     # PowerShell: $env:LLM_URL = "http://localhost:8081/v1"
export EMBED_URL=http://localhost:8082/v1
export QDRANT_ADDR=localhost:6334

go run ./cmd/ragserver ingest ./data   # index documents
go run ./cmd/ragserver serve           # start the server on :8080

# or build the binary
go build -o bin/ragserver ./cmd/ragserver
./bin/ragserver serve
```

Both subcommands read the same environment variables (see [Configuration](#configuration)).

## Design decision: one binary, two subcommands

Serving questions and ingesting documents could live in one server process (an upload endpoint) or in two separate programs. This project uses a middle way: **one binary with two subcommands**, deployed from **one Docker image** with different start commands:

```yaml
ragserver:
  image: minimalistic-go-rag
  command: ["serve"]
ingest:
  image: minimalistic-go-rag
  command: ["ingest", "/data"]
```

Why:

- **One codebase, one image, one release.** Both subcommands share the same packages (embedding client, chunker, Qdrant access), so they can never drift apart, for example by using different embedding models or chunk settings.
- **Bulk ingest never slows down chat.** Re-indexing thousands of documents keeps the embedding model busy for minutes. As a separate one-off job, it doesn't compete with live users the way it would inside the server.
- **It scales safely.** `serve` runs as many replicas as needed. `ingest` runs exactly once per job. Inside a replicated server, a "re-index everything" request could run several times, or on whichever replica receives it.
- **Different lifecycles, different deployment.** `serve` is a long-running service; `ingest` is a job (`docker compose run`, a Kubernetes Job or CronJob, or a CI step when documents change).
- **No admin endpoint needed to start.** Changing what the bot knows doesn't require a public upload endpoint and the extra authentication it would need.

**Later:** an admin `POST /api/documents` endpoint for single uploads can be added to `serve` without restructuring, since it reuses the same `internal/core/ingest` package. Bulk re-indexing stays a job.

## Re-running ingest

`ragserver ingest` is **idempotent**: you can run it as often as you like (nightly, on every document change in CI, or by hand). Each run brings Qdrant in line with the documents in the folder, without duplicates.

```bash
ragserver ingest ./data            # incremental: only new or changed files
ragserver ingest ./data --prune    # also remove chunks of files that were deleted
ragserver ingest ./data --rebuild  # full rebuild into a new collection, then switch over
```

With Docker Compose, give the whole command to add an option: `docker compose run --rm ingest ingest /data --prune`.

### How it works

| Mechanism | What it does | Why |
|---|---|---|
| **One file at a time** | Each file is read, chunked, embedded and stored before the next one is read | Memory use depends on the largest file, not on the size of the folder. If a run stops halfway, the files already stored are skipped next time. |
| **Deterministic chunk IDs** | Each chunk's ID is derived from `hash(doc_path + "#" + chunk_index)` | Re-inserting a chunk overwrites it instead of creating a duplicate. Duplicates would crowd other relevant chunks out of the results. |
| **Replace per document** | For a changed file, the new chunks overwrite the old ones, and any left over from a longer version are deleted. The first chunk is written last | Handles edits, including documents that got shorter, so no stale chunks remain. If a run fails halfway, the document still has its old hash and is processed again. |
| **Content hash** | Each chunk stores the file's SHA-256 in its payload; unchanged files are skipped | Re-runs only embed what changed, so a run with no changes finishes in seconds. |
| **`--prune`** | After all files were processed without errors, deletes the chunks of documents that are no longer in the folder. Refuses to run if the folder has no documents | Removed documents stop influencing answers. It's opt-in so pointing ingest at a partial folder by mistake doesn't wipe the index. |
| **`--rebuild` with an alias** | Builds into a new collection (e.g. `company_docs_20261230_020000_123`), then atomically points the `company_docs` alias to it and deletes the old one. If it fails or is stopped, the new collection is discarded and the old one stays | Users never see an empty or half-built index. Use it after changing the embedding model or chunk settings. |

`ragserver serve` always queries the alias (`COLLECTION`), never a concrete collection, so switches are invisible to users.

### Rules

- **Only one ingest runs at a time.** Two concurrent runs could interleave deletes and inserts, and a run during a rebuild would lose its changes. `ingest` therefore takes a [lock](#the-ingest-lock). If you start it automatically, still use a single place, e.g. a Kubernetes CronJob with `concurrencyPolicy: Forbid` or one CI pipeline, so that runs are not rejected.
- **Use `--rebuild` whenever the embedding model or chunk settings change.** Vectors from different models, or chunks cut differently, must not be mixed in one collection.

### The ingest lock

Only one `ingest` can run at a time per `COLLECTION`, even if you start it on several machines. The lock is kept in Qdrant, because that is what all instances share. `serve` only reads and needs no lock, so you can run as many replicas of it as you like.

The lock is a single record in its own collection (`company_docs_lock`):

```
owner:     a random ID of the run that holds the lock
heartbeat: a number that this run increases every 10 seconds
```

```mermaid
flowchart TD
    A[ingest starts] --> B{Is there a lock?}
    B -- no --> C[Create it and run]
    B -- yes --> D{Does the heartbeat<br/>change within 60 s?}
    D -- yes --> E[Exit: another ingest is running]
    D -- no --> F[Take over the lock and run]
    D -- lock removed --> C
    C --> G[Remove the lock at the end]
    F --> G
```

| Situation | What happens |
|---|---|
| Another run is active | The new run sees the heartbeat change, usually within about 10 seconds, and exits with an error. If the other run finishes in the meantime, the new one starts. |
| A run fails or is stopped (Ctrl+C, `docker stop`) | It removes its lock before it exits. |
| A run crashes or is killed | Its lock stays, but the heartbeat stops. The next run takes over after 60 seconds. |
| A run loses its lock, e.g. because the computer was asleep or Qdrant was not reachable | It notices at its next heartbeat, or after about 30 seconds without contact, and stops with an error. |

**Why two runs can't both get the lock:** checking and writing is a single step in Qdrant. A run never asks "is it free?" and then writes. It says "create this record only if there is none", or "replace it only if owner and heartbeat are still the ones I saw". Of several competing runs, only the first succeeds. Afterwards, each one reads the record to see whether it is the owner.

**Why a counter and not a time:** the clocks of two machines may differ. A waiting run only checks whether the number changes, and measures the 60 seconds with its own clock.

**Limits:** a run that freezes for more than a minute and then wakes up can still write for a few seconds, until it notices that the lock is gone. If that happens, run `ingest --rebuild`. The lock also relies on a single Qdrant server and has not been tested with a Qdrant cluster.

## API

### `POST /api/chat`

```json
{
  "message": "How many vacation days do I get?",
  "history": [
    { "role": "user", "content": "Hi" },
    { "role": "assistant", "content": "Hello! How can I help?" }
  ]
}
```

Streams Server-Sent Events:

```
event: sources
data: {"sources": ["hr-handbook.md"]}

event: token
data: {"text": "You get"}

event: done
data: {}
```

`sources` is empty if no document matches the question. If something fails while answering, the stream ends with an `error` event instead of `done`:

```
event: error
data: {"error": "the answer could not be generated"}
```

Errors before the first event are returned as JSON (`{"error": "..."}`) with status `400` for an invalid request, `502` if a model or Qdrant is not available, or `503` if too many questions are being answered (see `MAX_CHATS`).

`message` may have at most 1000 characters. `history` is optional. The API keeps no state, so the client sends recent messages with each request. Only the latest 1500 characters of them are used, and only `message` is used to search the documents.

### `GET /health`

Returns `200 OK` when the service is up.

## Configuration

All settings are environment variables (see `docker-compose.yml`).

| Variable        | Default               | Description                              |
|-----------------|-----------------------|------------------------------------------|
| `PORT`          | `8080`                | API port                                 |
| `LLM_URL`       | `http://llm:8080/v1`  | OpenAI-compatible chat endpoint          |
| `EMBED_URL`     | `http://embed:8080/v1`| OpenAI-compatible embeddings endpoint    |
| `QDRANT_ADDR`   | `qdrant:6334`         | Qdrant gRPC address                      |
| `COLLECTION`    | `company_docs`        | Qdrant collection alias (see [Re-running ingest](#re-running-ingest)) |
| `TOP_K`         | `5`                   | Chunks retrieved per question            |
| `MIN_SCORE`     | `0.45`                | Minimum similarity for a chunk to count  |
| `CHUNK_SIZE`    | `1500`                | Max characters per chunk (ingest)        |
| `CHUNK_OVERLAP` | `200`                 | Overlap between chunks (ingest)          |
| `MAX_CHATS`     | `12`                  | Questions answered or waiting at the same time, per replica. Further ones get `503` |
| `COMPANY_NAME`  | `ACME`                | Used in the system prompt                |

If you raise `TOP_K` or `CHUNK_SIZE`, also raise `--ctx-size` of the `llm` service. Documents, history, question and answer share the context of a chat, which is `--ctx-size` divided by `--parallel` (4096 tokens by default).

### Models

| Role       | Default                              | Size    |
|------------|--------------------------------------|---------|
| Chat       | Qwen2.5-1.5B-Instruct (Q4_K_M, GGUF) | ~1 GB   |
| Embeddings | bge-m3 (GGUF)                        | ~0.6 GB |

See the [benchmark](#chat-model-benchmark) for a comparison with larger chat models. With a slower model, also lower `MAX_CHATS`: an answer is stopped after 5 minutes, including the time it waits.

Any GGUF model works, but check its license. Change the `-hf` argument of the `llm` or `embed` service in `docker-compose.yml`. If you change the embedding model, run `ragserver ingest ./data --rebuild`, since vectors from different models aren't compatible. Until the rebuild is finished, chat answers are unreliable or fail, because questions are already embedded with the new model while the stored vectors are still from the old one. Plan this for a quiet time.

## Project structure

```
.
├── cmd/
│   └── ragserver/
│       └── main.go       # entry point: subcommands + wiring (composition root)
├── internal/
│   ├── core/             # business logic, no infrastructure imports
│   │   ├── rag/          # chat use case, its ports, prompt building
│   │   └── ingest/       # ingest use case, its ports, Markdown-aware chunker
│   ├── adapters/
│   │   ├── llamacpp/     # Embedder + ChatModel (OpenAI-compatible API)
│   │   ├── qdrant/       # VectorStore
│   │   └── files/        # document loader (reads .md / .txt from a folder)
│   └── server/           # HTTP handlers + SSE streaming (driving adapter)
├── data/                 # your documents (git-ignored)
├── Dockerfile            # builds one image containing ragserver
└── docker-compose.yml
```

`cmd/` holds the program's entry point and stays thin. The logic lives in `internal/`, which Go keeps private to this repository. See [Architecture](#architecture-ports-and-adapters) for how the packages depend on each other.

## Architecture: ports and adapters

The code follows a hexagonal (ports and adapters) architecture. The core logic doesn't know about Qdrant, llama.cpp or HTTP. It declares what it needs as small Go interfaces (**ports**), and the infrastructure code implements them (**adapters**).

```mermaid
flowchart LR
    H[server<br/>HTTP + SSE] --> C
    CLI[cmd/ragserver<br/>ingest command] --> I
    subgraph core [Core: no infrastructure imports]
        C[rag.Service]
        I[ingest.Service]
    end
    C -. Embedder .-> L[adapters/llamacpp]
    C -. ChatModel .-> L
    C -. VectorStore .-> Q[adapters/qdrant]
    I -. Embedder .-> L
    I -. VectorStore .-> Q
    I -. Loader .-> F[adapters/files]
```

### Ports

Defined in the core packages, where they're used:

```go
// internal/core/rag/ports.go
type Embedder interface {
    Embed(ctx context.Context, texts []string) ([][]float32, error)
}

type VectorStore interface {
    Search(ctx context.Context, vector []float32, limit int) ([]Chunk, error)
}

type ChatModel interface {
    Stream(ctx context.Context, msgs []Message, onToken func(string) error) error
}
```

### Wiring

All concrete types meet in one place, `cmd/ragserver/main.go`:

```go
embedder := llamacpp.NewEmbedder(cfg.EmbedURL)
chat     := llamacpp.NewChat(cfg.LLMURL)
store    := qdrant.New(qdrantClient, cfg.Collection)

svc := rag.NewService(embedder, store, chat, rag.Options{TopK: cfg.TopK, MinScore: float32(cfg.MinScore), CompanyName: cfg.CompanyName})
http.ListenAndServe(":"+cfg.Port, server.New(svc, cfg.MaxChats))
```

No dependency injection framework: dependencies are passed to constructors by hand.

### Why

- **Testable core.** The RAG and ingest logic can be tested with tiny in-memory fakes. No Qdrant, no model, no network, and tests run in milliseconds.
- **Swappable infrastructure.** Replacing Qdrant with pgvector, or llama.cpp with Ollama or a hosted API, means writing one new adapter. The core and the HTTP layer don't change.
- **Clear dependency direction.** Adapters depend on the core, never the other way round. Infrastructure details can't leak into the business logic.
- **Idiomatic Go.** Go has no classes, but structs, methods and implicitly satisfied interfaces give the same separation. An adapter doesn't declare which interface it implements; matching method signatures are enough.

### Conventions

- **Define interfaces where they're consumed** (in `rag`, `ingest`), not where they're implemented.
- **Accept interfaces, return structs:** constructors take ports as parameters and return concrete types.
- **Keep ports small** (1 to 3 methods), so they're easy to fake.
- **Add an interface only when needed:** for a real second implementation or a test fake. Not every struct gets one.

## Testing

```bash
go test ./...                          # unit tests: core with fakes, HTTP with httptest
go test -tags=integration ./...        # also adapter tests against real Qdrant and llama.cpp
```

| Layer | How it's tested |
|---|---|
| Core (`rag`, `ingest`) | Unit tests with in-memory fakes for every port |
| HTTP (`server`) | `net/http/httptest` with a fake service, including SSE output |
| Adapters (`adapters/*`) | Integration tests against real services (e.g. via `testcontainers-go`), behind the `integration` build tag so they don't run on every `go test` |

### Demo data

`testdata/docs` holds documents of a fictional company in English and German, and [`testdata/questions.md`](testdata/questions.md) has questions with the expected answers. To index them without copying anything to `data/`:

```bash
docker compose run --rm -v "${PWD}/testdata/docs:/data:ro" ingest
```

### Chat model benchmark

Does a larger chat model give better answers? Three sizes of Qwen2.5-Instruct (all Q4_K_M) answered the 21 [demo questions](testdata/questions.md) three times each, 63 answers per model. Everything else was the same: documents, prompt, settings and embedding model.

| | 1.5B (default) | 3B | 7B |
|---|---|---|---|
| **Answers without a factual error** | 55 of 63 (87%) | 55 of 63 (87%) | 57 of 63 (90%) |
| **Questions right in all 3 rounds** | 17 of 21 | 18 of 21 | 19 of 21 |
| No invented answer if the documents have none | 5 of 9 | 9 of 9 | 9 of 9 |
| Answers in the wrong language | 7 | 7 | 6 |
| **One user:** first word / full answer (median) | 3.2 s / 3.8 s | 6.6 s / 7.6 s | 15.4 s / 17.9 s |
| **Four at a time:** full answer, median / slowest | 12 s / 42 s | 25 s / 76 s | 57 s / 179 s |
| Answers per minute, four at a time | 15 | 8 | 3.4 |
| Memory of the `llm` container | 1.2 GB | 3.1 GB | 4.7 GB |
| License | Apache 2.0 | Qwen Research (non-commercial) | Apache 2.0 |

Every model passed 15 of the 21 questions in all rounds. These are the other six:

| Question | 1.5B | 3B | 7B | What went wrong |
|---|---|---|---|---|
| Can I work from Spain for two weeks? | 3/3 | **0/3** | **0/3** | "Working from outside the EU is not possible", although Spain is in the EU |
| Wie erreiche ich den IT-Support? | **0/3** | 1/3 | **0/3** | 1.5B and 7B give the right contact but wrong hours, 3B describes the customer support instead |
| How much can a hotel in Munich cost? | 2/3 | 3/3 | 3/3 | 120 euros, the limit for other cities |
| Darf ich von Berlin nach München fliegen? | 3/3 | **0/3** | 3/3 | "Yes, in Economy Class", although domestic flights are not allowed |
| Gibt es eine Kantine? | **0/3** | 3/3 | 3/3 | Invents a canteen |
| What is the capital of France? | 2/3 | 3/3 | 3/3 | "Paris", from its own knowledge |

**Conclusion:** 1.5B stays the default. On a CPU, 7B takes almost five times as long and is only slightly more accurate. Its real advantage is that, like 3B, it did not invent answers in this test. If that matters most and you have a GPU, use 7B. 3B has no advantage that makes up for its license.

**How it was measured:**

- AMD Ryzen 9 5900HX (laptop), no GPU, Docker with 16 threads and 8 GB RAM, `--parallel 4 --ctx-size 16384 --cache-ram 0`, one model at a time. Round 1 asked one question at a time, rounds 2 and 3 four at a time.
- The answers were graded by Claude, which read each one and compared it with the documents. Wrong means a false statement, or an answer about something else. Missing details (e.g. the March 31 deadline) and the wrong language did not count as wrong.
- One 7B answer was lost by the test script and asked again under the same load.
- 21 questions are few: a difference of one or two says little. The three rounds mostly repeat the same answers, so they do not make up for that. Test with your own documents before you decide.

## Scaling

`ragserver serve` is stateless, so scale it freely. The chat model is the bottleneck:

```bash
docker compose up -d --scale ragserver=3 --scale llm=2
```

Never scale `ingest`: it's a one-off job that should run exactly once per indexing run.

- Each `llm` replica serves several chats in parallel (`--parallel` flag).
- In production, run on Kubernetes with a HorizontalPodAutoscaler, or any container platform.
- With a GPU, use a CUDA image of llama.cpp and expect 10× or faster responses.

## Tips for better answers

- **Read your chunks.** If a chunk doesn't make sense on its own, it won't be retrieved well.
- **Keep headings in your documents.** The ingester adds the heading path to each chunk.
- **Build a test set** of 20 to 30 real questions with known answers, and re-check it after every change.
- **Small knowledge base?** Under ~10k tokens, putting everything in the system prompt can be simpler than RAG.

## License

MIT

## Development log

How this project is being built, step by step, and why in this order.

### Progress

- [x] **1. Project structure and configuration:** Go module, `serve` and `ingest` subcommands, environment variables, Dockerfile and Compose files. `serve` only answers `GET /health` so far.
- [x] **2. Ingest types and ports:** `Document`, `Chunk`, and the `Loader`, `Embedder` and `VectorStore` interfaces
- [x] **3. Chunker**, with unit tests
- [x] **4. Ingest service**, tested with in-memory fakes
- [x] **5. `files` adapter:** reads `.md` and `.txt` files from a folder
- [x] **6. `llamacpp` adapter:** embeddings
- [x] **7. `qdrant` adapter:** stores and replaces chunks
- [x] **8. Working `ragserver ingest`**, run against the real services
- [x] **9. RAG:** search, prompt building, chat model and streaming `POST /api/chat`
- [x] **10. `--prune`:** deletes documents whose file is gone
- [x] **11. `--rebuild`:** builds a new collection and switches the alias
- [x] **12. Lock:** only one ingest at a time
- [x] **13. Chat model benchmark:** 1.5B, 3B and 7B compared on the demo questions

### Decisions

**Ingest before RAG.** RAG searches Qdrant, so without ingested documents there is nothing real to test it against. Ingest also settles what is stored with each chunk (text, source file, heading path), which RAG then reads.

**Service before adapters.** The core decides what its ports look like. Starting with the Qdrant adapter would shape the interface around Qdrant's API and leak those details into the core. It is also faster to work on: with in-memory fakes, the logic can be tested without Docker or models. The risk is that a port doesn't quite fit the real system, but the interfaces are small, so changing one later is cheap.

**Chunker first within the core.** It is pure Go with no dependencies, and chunk quality has a large effect on answer quality.

**Folder only, no upload API yet.** New documents are added by copying them into `data/` and running ingest again. An upload endpoint needs authentication, and its files must also end up in the folder, or `--rebuild` would lose them. To keep the option open, the ingest service processes one document at a time, so an endpoint can reuse it.

**`--prune`, `--rebuild` and the lock last.** They build on the basic flow, so that has to work end to end first.

**Chunk IDs are UUIDs.** Qdrant only accepts UUIDs or integers as IDs, so the hash of path and chunk index is formatted as a UUID. Paths are relative to the ingested folder and use forward slashes, so every machine produces the same IDs.

**The heading path is stored separately from the text.** Both are embedded together, but `CHUNK_SIZE` only limits the text, so long headings do not shrink the chunks.

**Embed first, then replace.** All chunks of a document are embedded before the store is touched. If the model fails, the old version stays searchable and the next run tries again.

**Use cases grouped under `internal/core`.** `ingest` and `rag` stay separate packages, so neither can use the internals of the other, and each declares only the ports it needs. The shared folder makes the split between core and adapters visible in the tree.

**The chunker is an interface, although it is not a port.** There is only one implementation (`MarkdownChunker`) and no external system behind it, so this is an exception to "add an interface only when needed". It makes explicit that the service only uses `Split`, and lets another strategy be added without changing the service.

**Documents are processed one at a time.** The loader calls a function for each document instead of returning a list, so memory use depends on the largest file, not on the size of the folder. The downside is that an unreadable file is only found when its turn comes, after earlier files were already indexed. That is harmless, because the next run skips those. A callback was chosen over a Go iterator because it is simpler to implement and to fake in tests.

**Overwrite instead of delete and insert.** The first plan was to delete all chunks of a changed document and then insert the new ones. If the insert failed, the document would be missing from the answers until the next run. Overwriting avoids that gap. Writing the first chunk last, and reading the document hash only from that chunk, marks the document as complete.

**Official Qdrant client.** It is the first external dependency, and it raised the minimum version from Go 1.23 to 1.26.

**`MIN_SCORE` is 0.45.** In a test with 13 chunks and 19 questions in German and English, the right chunk always scored 0.48 or more, and questions without an answer in the documents 0.44 or less. The first default of 0.3 let unrelated chunks through. The value depends on the embedding model and the documents, so check it with your own.

**The main rules are repeated after the question.** Four wordings of the prompt were compared on 12 questions. Only the one that repeats "answer only from the documents" next to the question kept the default model from using its own knowledge (e.g. for "What is the capital of France?"). It still mixes up languages at times and gets some answers wrong. Larger models did not solve this, see the next decision.

**The chat model stays at 1.5B.** The expectation was that a larger model would fix most wrong answers. The [benchmark](#chat-model-benchmark) did not confirm it: 3B and 7B invent less, but make new mistakes when reading the documents, and are two to five times slower on a CPU.

**The client sees no error details.** They are written to the log, since they can contain internal addresses.

**`--prune` refuses an empty folder.** That is more likely a wrong path or a missing volume than the wish to delete everything. It also runs last, and only if every file was processed, because otherwise files that were not reached yet would look deleted.

**A rebuild is all or nothing.** The new collection is filled under a temporary alias (`company_docs_rebuild`) and only replaces the old one when every document is indexed. If it is stopped, it has to start again, and it needs disk space for both collections. In return, users never see a mix of old and new vectors. The temporary alias also lets the next rebuild find and remove what a crashed one left behind.

**Questions are limited, not queued without end.** The chat model answers 4 questions at a time (`--parallel`) and lets the others wait. With `MAX_CHATS` at 12, up to 8 wait, and further clients are told at once to try again, instead of waiting for minutes. The limit is shared by all users, so one client can still take every slot. Limits per user need some form of login first.

**The ingest lock is kept in Qdrant.** A lock file only works on one machine, and the data folder is mounted read-only. Redis or Postgres would be one more service just for a lock. Qdrant is already shared by all instances and supports conditional writes, which is all a lock needs. See [The ingest lock](#the-ingest-lock).
