---
worth: later
where: pkg/scheduler/feed_processor.go:ProcessBatch
added: 2026-12-29
---
# two articles with the same feed GUID get the same score

`ProcessBatch` maps the classification results by the GUID from the feed, and the classifier filters them
by it as well. A GUID is unique only inside one feed (`UNIQUE(feed_id, guid)`). When two feeds use the same
GUID and both articles are in one batch, the last result wins and both get its score, summary and topics.

How often it happens in real feeds is not known. It needs the same GUID in one batch, 10 articles by
default and 5 in the shipped config.

Fix: put the database id into the GUID field of the articles sent to the LLM, on a copy made for the
request, and match the results by that id. The stored GUIDs and the prompt format stay as they are.
