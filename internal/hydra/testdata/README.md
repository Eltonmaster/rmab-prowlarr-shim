# Hydra fixtures

Work item 1 needs one real NZBHydra2 search response, saved here as
`search-audiobook.xml`:

```
http://<hydra>/api?t=search&q=<a book title>&cat=3030&extended=1&apikey=<key>
```

Replace the API key with `REDACTED` everywhere in the file (it also appears
inside every `<link>` and `enclosure url`). Hand-written fixtures for errors
(`error-apikey.xml`) and empty results (`empty.xml`) live next to it.
