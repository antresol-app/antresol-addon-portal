# Provider Library: an Antresol addon

[Русский](README.ru.md)

Some IPTV providers sell, beside the channel playlist, a library of films and
series reached by a link of the form `portal::[key:<key>]http://…`. This addon
shows that library in [Antresol](https://antresol-app.github.io/antresol/) and
plays it in the Antresol player.

It brings no content and no provider of its own: you need your own
subscription, and its provider's link.

## What it does

- **Library** (from the profile menu): the provider's sections, search, the
  provider's filters and a poster grid that loads more as you scroll.
- A title opens with its poster, year, ratings and description. The seasons of
  a series are one title; then its episodes.
- Playback in the Antresol player, with the quality and the sound track of your
  choice. The place is remembered for each profile.
- **Watch ▾** on a film's or series' page offers the provider when its library
  certainly has the title (the same name, and the year for a film).
- In the iPhone, Android and TV apps that show addons' ways to watch, the same
  way appears on a title's page.

Not included: downloads, TV channels, the «Continue Watching» shelf, Watch
Together and subtitles.

## Set up

Antresol server 0.8.100 or newer; builds for linux/amd64, linux/arm64 and
darwin/arm64.

1. **Settings → Server → Extensions → Add Extension**, paste
   `https://github.com/antresol-app/antresol-addon-portal`, **Check**,
   **Install**.
2. **Settings → Server → Downloads & Sources → Provider Library**, paste the
   link, **Save**.

## Who can use it

Administrators, and adult profiles without an age limit. Kid profiles and
profiles with an age limit see nothing of it, and the server side refuses them.

## The link

The link holds your key. It is kept in the addon's data folder, shown masked
and never sent to a browser or written to the log. Browsers get the video,
pictures and lists through your server, which fetches them from the provider;
nothing is transcoded.

## Develop

```sh
make test                                   # Go
make test-web                               # web, no core checkout needed
make local ANTRESOL_CORE=../antresol        # dist-local/ for VAULT_ADDONS_DEV
tools/fakeportal/media.sh /tmp/portal-media # made-up video (ffmpeg)
go run ./tools/fakeportal -media /tmp/portal-media   # prints a link to it
```

## Licence

Licence: AGPL-3.0-or-later

The GNU Affero General Public License, version 3 or later (see `LICENSE`).
