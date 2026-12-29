---
worth: later
where: pkg/repository/item.go:DeleteOldItems
added: 2026-12-29
---
# cleanup age is off by the timezone offset

`CreateItem` stores `published` in UTC, `DeleteOldItems` passes the cutoff in local time, and SQLite
compares them as strings. West of UTC old items are deleted late, 5 or 6 hours in America/Chicago, which the
shipped docker-compose.yml sets. East of UTC they are deleted early, 9 hours in Asia/Tokyo. Confirmed with a
test: with a limit of 168h, an item 169h old stays in Chicago and one 160h old is deleted in Tokyo.

Fix: bind `time.Now().Add(-age).UTC().Format(SQLiteDateFormat)`, the format `CreateItem` uses. The test has
to set a timezone other than UTC, under UTC it passes either way.
