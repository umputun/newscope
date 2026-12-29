---
worth: later
where: pkg/llm/classifier.go:parseResponse
added: 2026-12-29
---
# an LLM answer without a score is saved as score 0

`parseResponse` accepts a result that has a known GUID and no `score`, or `score: null`. It decodes to 0, the
item gets `classified_at`, so the startup query skips it. Cleanup then treats it as a scored item and can delete
it. Confirmed with a test on both forms. It needs a malformed answer from the LLM, how often that happens is
not known.

Fix: decode the score as a pointer, only inside `parseResponse` and in both response modes, and drop each result
where it is missing. An explicit 0 and the other results of the batch stay valid. The item stays unscored then
and the next start queues it. Zeros already saved this way can't be told from real ones.
