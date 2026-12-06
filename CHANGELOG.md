# Changelog

## 0.2.0 (2026-12-06)

- `type` and `key` support every keyboard layout the firmware has, using the firmware's own tables: `cs-CZ`,
  `da-DK`, `de-CH`, `de-DE`, `en-CA`, `en-UK`, `en-US`, `es-ES`, `fr-CA`, `fr-CH`, `fr-FR`, `hu-HU`, `it-IT`,
  `ja-JP`, `nb-NO`, `nl-BE`, `pl-PL`, `pt-PT`, `ru-RU`, `sl-SI` and `sv-SE`, with short names such as `de`,
  `fr`, `da`/`dk` and `jp`. jkvm fetches the tables from the device when its firmware serves them (newer than
  0.5.11), else uses a copy built in from firmware `release/0.5.11`. Dead keys are followed by a space so they
  produce the character itself, and accented letters are typed as their dead key and then the letter. Text is
  NFC-normalised first. en-US and en-UK type every character as before, and en-US gains `§ ± ¶ « » ¬`.
  The da-DK layout was contributed in #7.
- `jkvm layouts` lists the layouts, the device's current one, and whether the tables came from the device or
  the built-in copy (and why). `--builtin` lists the built-in ones without connecting.
- Built with Go 1.26.11, which fixes GO-2026-6859 in `net/http`. Dependencies are updated to their latest
  versions, including pion/webrtc 4.2.29.

## 0.1.0 (2026-10-29)

First public release.

- `info`, `rpc` and `events`: device state, raw JSON-RPC calls and notifications.
- `snapshot` and `wait-screen`: PNG screenshots decoded from the H.264 stream with `ffmpeg`, and waiting for
  the screen to change.
- `type`: text through the device-side keyboard macro, checked against the `en-US` or `en-UK` layout before
  anything is sent. `-e` expands `\n`, `\t` and `\\`.
- `key`: key combinations such as `ctrl+alt+Delete`, `win+x` and `f11`, with modifiers pressed first.
- `mouse move`, `click` and `scroll`: absolute pointer in pixels or 0..1 fractions, and the wheel.
- `media`: mount an image from a URL or upload one to device storage (resumable), status and unmount.
- One session per device at a time, serialised with a lock file; signalling retries on a device that
  closes the socket right after a previous session.
- `display`: the video mode, the EDID in use, EDID presets, and `display set` / `display reset` to change the
  EDID, saving the previous one.
- `--host` (or `JKVM_HOST`) is required; there is no default device address.
- GNU-style flags (`--host`, `-o/--output`, ...) that can go before or after the command, `--help` with
  examples for every command, `--version`, and `jkvm completion bash|zsh|fish`. Release archives include the
  completion scripts.
- Exit codes: 0 success, 1 failure, 2 usage error. A character the layout can't type is a usage error.
