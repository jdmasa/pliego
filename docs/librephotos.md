# Photos from LibrePhotos

Pliego can take photos for a book from a self-hosted [LibrePhotos](https://github.com/LibrePhotos/librephotos)
server, for example one on the home network at `http://192.0.2.10:3000`. Code: `internal/librephotos` (client,
sign-ins), `internal/server/librephotos.go` (endpoints), `web/js/editor/librephotos.js` (dialog).

## 1. For the user

1. In the editor, open the **Photos** tab at the bottom and click **From LibrePhotos…**.
2. Paste the public link of a shared album (in LibrePhotos: open the album, **Share**, copy the public link), for
   example `http://192.0.2.10:3000/public/s/0123abcd4567`, and click **Show photos**.
3. The dialog shows the album title and its photos, all chosen. Click photos to leave them out, or use
   **Select all** / **Select none**. Videos are left out.
4. Not signed in, the note says: *These are reduced copies (about 1530 × 2040). Sign in to your LibrePhotos to get
   the original photos.* Type the LibrePhotos user name and password and click **Sign in** to get the originals.
   **Stay signed in on this computer** keeps the sign-in after Pliego is closed (desktop mode only). **Sign out**
   ends it.
5. Click **Import N photos**. A bar shows the progress; each imported photo gets a green mark and a tooltip with
   its quality and pixel size. The photos appear in the Photos tab. A photo that is already in the book is not
   stored again.

## 2. How it works

The browser only talks to Pliego; the Pliego server talks to LibrePhotos.

| step | Pliego endpoint | LibrePhotos request |
|---|---|---|
| open the link | `POST /api/librephotos/albums {link}` → `{album, server, title, photos, videos, account}` | `GET /api/public/albums/s/{slug}/` (anonymous) |
| thumbnails | `GET /api/librephotos/albums/{album}/thumbs/{hash}` | `GET /media/square_thumbnails/{hash}`, else `/media/thumbnails_big/{hash}` (anonymous, never with a token) |
| sign in | `POST …/albums/{album}/signin {username, password, remember}` → `{account}` | `POST /api/auth/token/obtain/ {username, password[, remember_me, renewable]}` → `{access, refresh}` |
| renew | (inside import) | `POST /api/auth/token/refresh/ {refresh}` → `{access[, refresh]}` (rotation is followed) |
| sign out | `POST …/albums/{album}/signout` → `{account}` | none (the tokens are dropped) |
| import one photo | `POST /api/projects/{pid}/librephotos {album, hash}` + `X-Pliego-Session` → Uploaded + `{quality, width, height}` | `GET /media/photos/{hash}?original=1` with `Authorization: Bearer <access>`, or `GET /media/photos/{hash}` anonymously |

`album` is a random key Pliego makes when a link is opened. It pins the LibrePhotos server of that link and the
photos of that album: the other endpoints reach only that server and only those photos (a hash that is not in the
album is 404). Keys last 6 hours (`album_expired`: open the link again); at most 32 are kept.

The link parser accepts `…/public/s/<slug>`, the SPA's `#/public/s/<slug>`, the API form
`…/api/public/albums/s/<slug>/` and a path prefix (`http://nas/librephotos/public/s/<slug>`); a link without a
scheme gets `http://`. Only `http` and `https`, no user info in the URL.

The import stores each file through `edit.Manager.Upload`, the code path of **Add photos** (editor.md §8): the
edit session is checked, the bytes are stored **unchanged**, deduplicated by hash, with the same size limit
(`--max-image-upload`, 200 MB) and megapixel limit. The format is **sniffed from the bytes**: LibrePhotos sends its
JPEG copies as `Content-Type: image/webp`, so the header is never used. The file name is the original one when
LibrePhotos names it (`Content-Disposition`), else `<album title> NNN.<ext>` (NNN = place in the album). An
original keeps its EXIF (date, camera, orientation) because the bytes are untouched; reduced copies have none.

`quality` in the answer:

| value | when |
|---|---|
| `original` | signed in, and LibrePhotos named the file or the signed-in user owns the album |
| `copy` | signed in, but neither: LibrePhotos may have sent its full-size copy without metadata (§4) |
| `reduced` | not signed in: LibrePhotos' copy for visitors of a public album (1530 × 2040 on the server tested) |

A HEIC or AVIF original (iPhone), which Pliego cannot draw yet (ADR-023), is replaced by LibrePhotos' JPEG copy for
visitors; the answer then says `reduced` and `original_format: heic`.

## 3. What is stored

- **In the book:** only the photo files in `images/`, exactly as LibrePhotos sent them. No link, token, user name or
  server address is written into a book folder.
- **In memory (Pliego process):** per LibrePhotos server, the user name, the access token and the refresh token.
  Gone on sign-out or when Pliego stops.
- **On disk, only with "Stay signed in" (desktop mode):** `os.UserConfigDir()/pliego/librephotos.json` (on Windows
  `%AppData%\pliego\librephotos.json`), owner-only file, with the server address, the user name and the **refresh
  token only**: never the password, never the access token. Sign-out, or a refresh token LibrePhotos refuses,
  removes the entry (and the file when it is empty).
- **Never:** the password (it is sent once to LibrePhotos and dropped); tokens in answers, logs or error messages
  (tests check the answers and the log for them).

## 4. How the originals are obtained (verified)

Checked against the LibrePhotos source (`apps/backend/api/views/media.py`, `api/accounts/authentication.py`,
`packages/api-client/src/schemas/auth.ts`, branch `dev`, December 2026) and, for the anonymous part, against the
user's own server:

- `/media/photos/<hash>` is `UnifiedMediaAccessView` → `_serve_original_media`. Its authentication classes are
  `JWTCookieAuthentication` (the `Authorization: Bearer` header first, then the `jwt` cookie) and Basic auth. So the
  access token from `/api/auth/token/obtain/` works as a Bearer header; no cookie or download job is needed.
- For the **owner**, or a user the photo is **shared with directly**, it serves the photo's `main_file`, the
  untouched original (`_generate_response_original`; through nginx with `X-Accel-Redirect` and a
  `Content-Disposition` naming the file). For a photo edited in LibrePhotos the owner gets the edited picture unless
  the request says `?original=1`; Pliego always sends it with a token (it is ignored for anyone else).
- A user who sees the photo through a **library or album share** that keeps originals back, and an **anonymous
  visitor** of a public album (whose share switches are off), get `_library_copy_response`: a copy without
  metadata, never named. That is why `quality` is `copy` for a signed-in user who is not the owner and gets no file
  name.
- The download-job API (`POST /api/photos/download` → ZIP) is not used: it needs the same sign-in and adds a ZIP
  step for nothing.

Not tested against the real server: the signed-in path (Pliego does not have the password). The protocol is tested
against a fake LibrePhotos (`internal/librephotos/lptest`).

## 5. Security

- **Who may call:** the endpoints sit behind Pliego's own sign-in (the token cookie). The POSTs also need the
  CSRF header `X-Pliego-Request` and a same-origin `Origin` (ADR-019), like every write. The thumbnail GET is a
  plain `<img>` request, like the other picture GETs.
- **Where Pliego connects (SSRF):** only to the scheme and host of the pasted link, only on fixed LibrePhotos
  paths. Redirects are followed only on the same scheme and host (at most 5); a redirect anywhere else is refused
  (`refused_host`) before any request goes there, so a token never leaves that host. The dialer refuses link-local
  (cloud metadata `169.254.169.254`), multicast and unspecified addresses, checked on the resolved address (so DNS
  tricks don't help); no HTTP proxy is used.
- **Server-mode decision:** in server mode (`pliego serve --server`, a non-loopback listen address, …) Pliego
  additionally refuses loopback addresses, so it can't be pointed at its own machine's services, and it never
  writes a sign-in to disk. Private LAN addresses stay allowed in both modes, because a self-hosted LibrePhotos
  lives there. The risk that remains in server mode is that someone with Pliego access can make Pliego send GETs to
  fixed LibrePhotos paths on a LAN host; only answers that parse as LibrePhotos JSON or sniff as pictures come
  back, so no other page can be read through it. Sign-ins are per Pliego process and shared by everyone who can use
  that Pliego (server mode has one access token anyway).
- **Limits:** album answer 16 MB and 10 000 photos; token answers 1 MB; thumbnails 8 MB; one photo
  `--max-image-upload` (200 MB) and 150 megapixels; connect 10 s, answer headers 30 s, album / sign-in / thumbnail
  30 s in all, one photo 10 minutes. Two photos are downloaded at a time (the dialog's queue).
- **Error texts:** LibrePhotos' own error text is never shown; Pliego maps failures to codes: `bad_link`,
  `unreachable`, `refused_host`, `not_found`, `sign_in_failed`, `throttled`, `signed_out`, `too_large`,
  `bad_answer`, `album_expired`.

## 6. Tests

- `internal/librephotos/client_test.go`: link parsing, address rules, the public album, thumbnails and photos with
  the Content-Type lie, sign-in with the remember flags, `?original=1`, expired token → renewal with rotation, the
  old refresh token refused, redirects to another host or port refused, size limits, server-mode loopback refusal,
  non-LibrePhotos answers, the refresh-token-only file.
- `internal/server/librephotos_test.go`: auth and CSRF on every endpoint, the whole flow (reduced → sign in →
  original stored unchanged → renewal → owner without a file name → refused refresh signs out and removes the saved
  token → sign out → reduced), "copy" for a non-owner, server mode, and no token or password in any answer, the log
  or the book folder.
- `web/test/librephotos-test.js` (webtest): the notes, labels and summary, and the dialog against a stubbed API.
- Real server (manual, scratch book, 2 photos, deleted afterwards): the public link of a 65-photo album gave
  `reduced` JPEGs of 1530 × 2040 and 2048 × 1536 without EXIF, byte-equal to LibrePhotos' own answer; importing one
  again reported a duplicate.

## 7. Open points

- The signed-in path has not been tried against a real LibrePhotos (no password available); the fake follows the
  source.
- The LibrePhotos date of a reduced copy (no EXIF) is not kept; Pliego has no field for it yet.
- Albums shared with a user (not public) and the user's own albums can't be browsed yet; only public links.
