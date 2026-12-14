# Changelog

## 1.3.4

- `helo templates push` prints the template's link in Helo once it's saved. Set `HELO_WEB_URL`, in the environment or the credentials file, to link to Helo somewhere other than https://app.helohq.com.

## 1.3.3

- The preview page says it's a local preview, and that `helo templates push` saves it to Helo.

## 1.3.2

- The preview page's browser tab is titled with the template's name, so you can tell previews apart. Drafts pulled with an earlier helo keep the plain title until pulled again.

## 1.3.1

- `helo login` shows a `*` for each character of the API key, so you can see your paste worked.
- `helo templates preview` says plainly whether it opened the page in a browser, so the preview no longer ends up open twice.
- `helo templates pull` replaces an earlier draft of the template instead of refusing, so starting over is one command and the next `helo templates preview` opens the page again.

## 1.3.0

- Changed `helo templates preview` without `--open` to print the preview file's path and say that
  an open preview updates itself.
- Changed `helo templates pull` to keep drafts in `helo-templates/<template-id>/` rather than
  `.helo/templates/<template-id>/`, so they're visible in your project. Move existing drafts there
  to keep editing them.

## 1.2.0

- `--template` now accepts `"mode"`: `"liquid"` (the default) renders full Liquid, `"simple"` only
  replaces `{{ key }}` with values from `data`, and `"none"` sends the content as written.
- `--headers` and `--metadata` now only accept string values, and reject anything else before sending
  instead of failing with a 400 from the API.

## 1.1.1

- `helo templates preview` notices when the browser couldn't be opened, as happens inside a coding agent's sandbox, and
  prints the preview page's path to open instead.
- `helo templates pull` writes `test-data.json` the way the template uses its variables: `{{ order.total }}` makes
  `order` an object, and a `{% for item in order.items %}` loop makes `order.items` a list of two items with the fields
  used on each.

## 1.1.0

- Added `unsubscribeMode` to channels.

## 1.0.0

- **Breaking**: Activity list endpoints now take a `cursor` pagination parameter (replaces `after` parameter, which deprecated).
- Added `eventId` to activity events response (a stable, unique identifier for each event).

## 0.7.2

- `helo templates preview` now notices when the browser couldn't be opened, as happens inside a coding agent's sandbox,
  and prints the preview page's path to open instead. It used to say nothing, so the agent thought the preview was open.

## 0.7.1

- `helo templates pull` now writes `test-data.json` the way the template uses its variables: `{{ order.total }}`
  makes `order` an object, and a `{% for item in order.items %}` loop makes `order.items` a list of two items with
  the fields used on each. They used to be single placeholders, so the preview left fields and loops empty.

## 0.7.0

- Added `helo login`, which asks for an API key and saves it in the credentials file. When there's no API key,
  commands now suggest running it.

## 0.6.1

- `helo templates pull` now fills `test-data.json` with placeholders like `"[First name]"`, so the preview
  shows where each variable goes, and the draft's README asks coding agents to keep test data in that style.

## 0.6.0

- Added `helo templates pull`, `preview` and `push`, for editing a template as local files, yourself or
  with a coding agent. `pull` copies a template into `.helo/templates/<template-id>/`; `preview` renders
  your edits into a page in the browser, without saving anything; `push` saves them, and is refused if
  the template has changed in Helo since the pull.
- Path parameters are now URL-encoded. An ID containing characters such as `/`, `?` or `#` is sent as
  that ID, where it used to change the request's path and query.

## 0.5.0

- Added `validation` parameter to batch sending requests, allowing control over the processing behaviour of partial failures.

## 0.4.0

- Commands now retry a request that fails with a network error, a timeout, or a `408`, `429`
  or `5xx` response, up to 2 times, when sending it again can't do anything twice. The
  `helo sending` commands generate an idempotency key for this unless you pass
  `--idempotency-key`.
- Each request attempt now times out after 30 seconds instead of waiting indefinitely on a
  stalled connection.

## 0.3.2

- Improved the help for the `helo templates` commands: each now describes
  what it does, including MJML support, and the content flags list their
  maximum lengths.

## 0.3.1

- Fixed every command panicking at startup with `render-draft flag redefined: data`. The template
  variables of `templates render` and `templates render-draft` are now given as `--template-data`.

## 0.3.0

- Added sending template management
- Added support for custom tracking domains

## 0.2.1

- Fixed array query parameters whose items are an enum, such as `eventTypes` on `Activity.ListEvents`
  (`helo activity list-events --event-types`): they were sent as `[bounced complained]` instead of
  `bounced,complained`.

## 0.2.0

- Settings that aren't in the environment (`HELO_API_KEY`, `HELO_TOKEN`, `HELO_CHANNEL_ID`, `HELO_BASE_URL`) are
  now read from `~/.config/helo/credentials`, a file of `KEY=value` lines (`$HELO_CREDENTIALS_FILE` moves it).
  That suits shells that don't load your profile, such as a coding agent's, and keeps the API key off the
  command line. `HELO_API_URL` is also accepted for the base URL.

## 0.1.2

- `helo` can now be installed with Homebrew (`brew install helo-email/tap/helo`) or with an install script
  (`curl -fsSL https://raw.githubusercontent.com/helo-email/helo-cli/main/install.sh | sh`), which verifies
  the download against the release's `checksums.txt`. Both avoid macOS's Gatekeeper warning for
  browser-downloaded binaries.

## 0.1.1

- Releases now include prebuilt binaries for macOS, Linux and Windows on amd64 and arm64, with a
  `checksums.txt`, so `helo` can be installed without Go: see the README. `helo --version` reports the
  release in these builds too.

## 0.1.0

- First release. `helo` has a command for every operation in the Helo API: channels, domains, sending,
  broadcasts, activity, statistics, suppressions and webhooks.
- Commands with a request body take it whole as JSON with `--data`, as well as field by field; flags
  override fields from `--data`. JSON values can be read from a file (`@path`) or stdin (`@-`), and
  unknown fields are rejected rather than ignored.
- Results are JSON on stdout. Errors go to stderr, as JSON with the API's error code, request ID and field
  errors when `--json` is set or stderr isn't a terminal, and the exit code says what kind of failure it
  was: 2 usage, 3 credentials, 4 not found, 5 rejected request, 6 worth retrying.
- `--dry-run` prints the request a command would send, with the API key redacted, without sending it.
- The API key is read from `--token`, `$HELO_API_KEY` or `$HELO_TOKEN`, and `--channel-id` defaults to
  `$HELO_CHANNEL_ID`.
- `--clear-channel-id` and `--clear-additional-headers` on `helo webhooks update` (or a `null` in
  `--data`) remove a webhook's channel scope or custom headers.
