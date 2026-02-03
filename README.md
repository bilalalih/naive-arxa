# ARXAviT (v0)

ARXAviT is a bounded cognitive runtime for building attachable intelligent systems.

It enforces a simple discipline:

- **Heap** = variable-size long-term memory (indexed, evictable)
- **Stack** = fixed-size working set (attention budget)
- **Cycle boundary** = build stack → operate → commit → flush

A minimal reference runtime is included (`cmd/arxavit`) and a safe tool executor adapter (`adapters/toolhost`)
runs allowlisted commands and stores tool outputs back into the heap.

## Why ARXAviT?
Most agent systems either:
- keep everything in context (expensive, doesn’t scale)
- retrieve ad-hoc (coherence loss, no stable working memory)

ARXAviT makes working memory a **first-class bounded structure**.

## Quickstart

```bash
go run ./cmd/arxavit
