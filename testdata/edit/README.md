# Editor test books (internal/edit)

Synthetic books for the save pipeline tests. No photos are stored here: the
tests generate the images they need in a temporary copy.

- `imported/`: written like the importer writes (Pliego's encoder), so every
  file re-encodes byte for byte. It has a wrap cover with `on:` items, a baked
  element, `x-` and unknown keys, comments, an item without an id, a rich text
  and an `x-` item.
- `handwritten/`: a small hand-written book with blank lines and aligned
  comments (the known encoder gap of editor.md §4.6).
