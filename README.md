# ytdlp-go

[![CI](https://github.com/andrew1284prod/ytdlp-go/actions/workflows/ci.yml/badge.svg)](https://github.com/andrew1284prod/ytdlp-go/actions/workflows/ci.yml)

**English** | [Русский](#русский)

A lightweight alternative to yt-dlp — **for YouTube only**. It downloads
audio (mp3/opus/flac/m4a/orig, tagged, into `~/Music`) and video
(bestvideo+bestaudio merged by stream copy, `--video --max-height N`) from
YouTube, and nothing else. One static 6.9 MiB Go binary, standard library
only, no Python. A measured comparison with yt-dlp — including where
yt-dlp is the better tool — is in [Why not yt-dlp](#why-not-yt-dlp).

## Get it

Prebuilt stripped binaries for Linux amd64/arm64 are on the
[releases page](https://github.com/Andrew1284prod/ytdlp-go/releases):

```sh
curl -L -o ytdlp-go https://github.com/Andrew1284prod/ytdlp-go/releases/download/v0.3.1/ytdlp-go_linux_amd64
chmod +x ytdlp-go
mv ytdlp-go ~/.local/bin/
```

Or build from source (Go 1.22+):

Requirements: Go 1.22+ to build. At runtime: `ffmpeg` for audio conversion
and video merging (not needed for `--audio-format orig`), `yt-dlp` only as
an optional fallback resolver, `mpv` only for `--play`.

```sh
git clone https://github.com/andrew1284prod/ytdlp-go.git
cd ytdlp-go
go build -o ytdlp-go .
# smaller release build (~7 MB instead of ~10 MB):
go build -ldflags="-s -w" -o ytdlp-go .
```

Zero third-party Go dependencies: standard library only.

## Usage

A download **type is required** — the tool never guesses it silently:

- pass `--audio-format …` for audio, or `--video --max-height N` for video;
- or run it in a terminal without them and it will ask you to choose
  type and quality interactively;
- in scripts (stdin is not a TTY) a missing type/quality argument is an
  error (`exit 2`, "missing required argument: …"), nothing is downloaded.

```sh
# download mp3 into ~/Music
./ytdlp-go --audio-format mp3 https://www.youtube.com/watch?v=dQw4w9WgXcQ

# keep the source stream as-is, no re-encoding (m4a/opus)
./ytdlp-go --audio-format orig <url>

# other formats and quality
./ytdlp-go --audio-format opus --audio-quality 160k <url>
./ytdlp-go --audio-format flac <url>

# video: bestvideo+bestaudio up to 720p, merged by stream copy
./ytdlp-go --video --max-height 720 <url>

# custom directory / filename template
./ytdlp-go --audio-format mp3 -P ~/Music/rock <url>
./ytdlp-go --audio-format mp3 -o "%(uploader)s - %(title)s.%(ext)s" <url>

# whole playlist, or just part of it
./ytdlp-go --audio-format mp3 <playlist-url>
./ytdlp-go --audio-format mp3 --playlist-items 1-3,5 <playlist-url>

# listen instead of downloading
./ytdlp-go --play <url>
```

With no URL arguments it starts in interactive mode: paste links one per
line (the type/quality choice happens once at the start, in a terminal).

## Options

| Option | What it does |
|---|---|
| `--audio-format` | `mp3` \| `m4a` \| `opus` \| `flac` \| `wav` \| `orig` (required for audio downloads, unless chosen interactively) |
| `--audio-quality` | `0-10` (0 = best) or a bitrate: `320k`, `128k` |
| `--video` | video download: bestvideo+bestaudio merged by stream copy (required for video, unless chosen interactively) |
| `--max-height` | max video height in pixels, e.g. `720`, `1080` (implies `--video`; required with `--video` unless chosen interactively) |
| `--merge-format` | merged container: `auto` (default, by codecs) \| `mp4` \| `mkv` \| `webm` |
| `-o, --output` | filename template: `%(title)s`, `%(id)s`, `%(uploader)s`, `%(ext)s`, `%(duration)s`, `%(playlist_index)s` |
| `-P, --paths` | output directory (default `~/Music`) |
| `-f, --format` | specific format id (`251`, `140`, `137`…) or `bestaudio` |
| `--playlist-items` | range to take, e.g. `1-3,5,7-9` |
| `--no-playlist` | a single video even if the URL has `list=` |
| `--overwrite` | overwrite existing files (default: skip) |
| `--embed-thumbnail` | embed cover art (mp3/m4a/flac) |
| `--no-embed-metadata` | do not write title/artist tags |
| `--play` | play via mpv instead of downloading |
| `-F, --list-formats` | list audio formats |
| `-g, --get-url` | print only the stream URL (clean stdout, for scripts) |
| `-j, --dump-json` | track metadata as JSON |
| `-s, --simulate` | show what would be downloaded |
| `--native-only` / `--ytdlp-only` / `--auto` | URL source (default `auto`) |

## How it works

1. **Resolve.** The native Innertube extractor asks the player API for a
   track (VISIONOS client first — its URLs are served in full; the
   ANDROID_VR/IOS/ANDROID URLs stop with 403 after roughly the first MiB,
   and WEB answers `UNPLAYABLE`). VISIONOS/ANDROID_VR also need a
   `visitorData` nowadays — the tool captures one from the first player
   response and retries with it. If native resolution fails, it falls back
   to the `yt-dlp` binary (VISIONOS client first, then yt-dlp's defaults).
   With `--native-only`, `yt-dlp` is never invoked.
2. **Download.** In bounded 10 MiB Range chunks, with resume from `.part`
   and retries. This matters: plain GETs from googlevideo get throttled to
   a crawl (~100 s for 1.3 MB measured), bounded ranges run at full speed
   (3.4 MB in ~1 s).
3. **Convert & shelve.** Audio: ffmpeg re-encodes or stream-copies (when the
   codec already matches) and writes metadata tags. Video: both streams are
   downloaded and merged with ffmpeg `-c copy` into the container picked by
   codec (mp4/webm/mkv, no re-encoding). The file lands in `~/Music` with a
   sanitized template name. Playlists are numbered `001 - Title`.

On some videos the CDN transiently returns 403 for whole format families —
the tool then walks to the next format, then to the other source.

Exit codes: `0` all ok, `1` something failed, `2` bad flag.

## Why not yt-dlp?

Because this is a different trade-off, not a replacement. Measured on the
same machine (Dec 2026, peak RSS via `getrusage`, median of repeated runs;
ytdlp-go figures are the **stripped** release build):

| Metric | ytdlp-go (stripped) | yt-dlp |
|---|---|---|
| Size on disk | **6.9 MiB**, one binary | 39.5 MiB standalone bundle; 31.7 MiB Python package + interpreter |
| Peak RAM, `--version` | ~5.5 MiB | ~49 MiB (Python), ~60 MiB (bundle) |
| Peak RAM, downloading the same 3.3 MiB audio track | ~12 MiB | ~73 MiB (Python), ~84 MiB (bundle) |
| Peak RAM, downloading 360p video (merged) | ~37 MiB | ~72 MiB (Python, measured) |
| Video quality | highest available up to `--max-height` (1080p download verified end-to-end; 4K format picking verified) | everything, incl. re-encode, subtitles, live |
| 403 behaviour | walked automatically: next format/pair, then the other source — a hard 403 failure after all retries was rare in testing | depends on client/PO-token; may need player-client args, cookies, impersonation or an update |
| Startup (`--version` wall time) | ~3 ms | ~0.41 s (Python), ~0.95 s (bundle) |
| Language & runtime | **Go** — compiled ahead-of-time to one static binary, standard library only; no interpreter, no JS runtime | **Python 3** — interpreter required (or the bundle); some YouTube clients also want a JS runtime (Deno/Node) |
| Scope | **YouTube only**: audio + video downloads and playlists; nothing else | 1000+ sites, video, subtitles, live, everything |
| When YouTube changes the API | one-person project: client-list or `visitorData`-style fixes are manual and can lag | large project: client churn, PO-token machinery and fixes usually land fast |
| Code shipped | ~2.5k lines, 1 Go file (+ tests) | ~241k lines, 1044 `.py` files (installed package) |

RAM/startup/download numbers: median of 5 (startup) / 3 (audio download) /
2 (video download) runs, yt-dlp 2026.12.06 (system Python install) and
2026.12.12 (standalone bundle), same 3.3 MiB itag-140 track for both tools
(audio) and the same 360p merged download (video). Network timings vary;
RAM figures were stable across runs. The 403 row reflects the author's
testing: initial 403s on one format family are common enough, but the
automatic walk to the next format/pair/source usually lands a servable
stream, so end users rarely see a hard failure.

### When to pick which

**Pick ytdlp-go when** all you download is YouTube audio and video and you
want it small: one 6.9 MiB binary with no Python to install, ~12 MiB peak
RAM on an audio download, ~3 ms startup in scripts, opinionated defaults
(mp3 into `~/Music`, numbered playlists), and 403s walked automatically
across formats and sources instead of failing in your face. It also fits
as a small component inside your own tools, instead of bundling a
39.5 MiB Python executable for one job.

**Pick yt-dlp when** you need anything beyond plain YouTube audio/video:
other sites, subtitles, live streams, re-encoding or postprocessing
chains, cookies/PO-token edge cases, obscure formats — or when YouTube
has just broken extraction again and you want the big project's fix
first. That is most of what the extra 32 MiB and ~60 MiB of RAM buy, and
for those jobs it is simply the right tool.

The CLI deliberately feels familiar to yt-dlp users (`-o`, `-P`, `-x`,
`--audio-format`, `--playlist-items`) — inspired by yt-dlp, not affiliated
with it.

## Disclaimer

Not affiliated with YouTube or the yt-dlp project. Downloading may violate
the YouTube Terms of Service and copyright holders' rights — use at your
own risk, only where allowed.

---

## Русский

Лёгкая альтернатива yt-dlp — **только для YouTube**. Качает с YouTube
аудио (mp3/opus/flac/m4a/orig, с тегами, в `~/Music`) и видео
(bestvideo+bestaudio, склейка stream copy, `--video --max-height N`) —
и больше ничего. Один статический бинарь на 6.9 MiB, только стандартная
библиотека Go, никакого Python. Замеренное сравнение с yt-dlp, включая
места, где лучше yt-dlp, — в разделе [«Почему не yt-dlp»](#почему-не-yt-dlp).

### Забрать себе

Готовые стрипнутые бинари для Linux amd64/arm64 лежат на
[странице релизов](https://github.com/Andrew1284prod/ytdlp-go/releases):

```sh
curl -L -o ytdlp-go https://github.com/Andrew1284prod/ytdlp-go/releases/download/v0.3.1/ytdlp-go_linux_amd64
chmod +x ytdlp-go
mv ytdlp-go ~/.local/bin/
```

Или собери из исходников (Go 1.22+):

Нужно: Go 1.22+ для сборки. В рантайме: `ffmpeg` для конвертации аудио и
склейки видео (не нужен при `--audio-format orig`), `yt-dlp` только как
опциональный фолбэк, `mpv` только для `--play`.

```sh
git clone https://github.com/andrew1284prod/ytdlp-go.git
cd ytdlp-go
go build -o ytdlp-go .
# компактная релизная сборка (~7 МБ вместо ~10 МБ):
go build -ldflags="-s -w" -o ytdlp-go .
```

Внешних Go-зависимостей ноль: только стандартная библиотека.

### Использование

Тип скачивания **обязателен** — программа молча его не угадывает:

- передай `--audio-format …` для аудио или `--video --max-height N` для видео;
- или запусти в терминале без них — спросит тип и качество интерактивно;
- в скриптах (stdin не TTY) отсутствующий аргумент типа/качества — ошибка
  (`exit 2`, «missing required argument: …»), ничего не качается.

```sh
# скачать mp3 в ~/Music
./ytdlp-go --audio-format mp3 https://www.youtube.com/watch?v=dQw4w9WgXcQ

# поток как есть, без перекодировки (m4a/opus)
./ytdlp-go --audio-format orig <url>

# другие форматы и качество
./ytdlp-go --audio-format opus --audio-quality 160k <url>
./ytdlp-go --audio-format flac <url>

# видео: bestvideo+bestaudio до 720p, склейка stream copy
./ytdlp-go --video --max-height 720 <url>

# своя папка / шаблон имени
./ytdlp-go --audio-format mp3 -P ~/Music/rock <url>
./ytdlp-go --audio-format mp3 -o "%(uploader)s - %(title)s.%(ext)s" <url>

# плейлист целиком или только часть
./ytdlp-go --audio-format mp3 <playlist-url>
./ytdlp-go --audio-format mp3 --playlist-items 1-3,5 <playlist-url>

# послушать вместо скачивания
./ytdlp-go --play <url>
```

Без URL-аргументов — интерактивный режим: ссылки по одной на строку
(выбор типа/качества — один раз в начале, в терминале).

### Ключи

| Ключ | Что делает |
|---|---|
| `--audio-format` | `mp3` \| `m4a` \| `opus` \| `flac` \| `wav` \| `orig` (обязателен для аудио, если не выбран интерактивно) |
| `--audio-quality` | `0-10` (0 = лучше) или битрейт: `320k`, `128k` |
| `--video` | скачивание видео: bestvideo+bestaudio, склейка stream copy (обязателен для видео, если не выбран интерактивно) |
| `--max-height` | максимальная высота видео в пикселях, напр. `720`, `1080` (подразумевает `--video`; обязателен с `--video`, если не выбран интерактивно) |
| `--merge-format` | контейнер склейки: `auto` (по умолчанию, по кодекам) \| `mp4` \| `mkv` \| `webm` |
| `-o, --output` | шаблон имени: `%(title)s`, `%(id)s`, `%(uploader)s`, `%(ext)s`, `%(duration)s`, `%(playlist_index)s` |
| `-P, --paths` | папка (по умолчанию `~/Music`) |
| `-f, --format` | конкретный format id (`251`, `140`, `137`…) или `bestaudio` |
| `--playlist-items` | диапазон, напр. `1-3,5,7-9` |
| `--no-playlist` | одно видео, даже если в URL есть `list=` |
| `--overwrite` | перезаписывать существующие (по умолчанию пропуск) |
| `--embed-thumbnail` | вшить обложку (mp3/m4a/flac) |
| `--no-embed-metadata` | не писать теги title/artist |
| `--play` | играть через mpv вместо скачивания |
| `-F, --list-formats` | список аудиоформатов |
| `-g, --get-url` | только URL потока (stdout чистый, для скриптов) |
| `-j, --dump-json` | метаданные JSON-ом |
| `-s, --simulate` | показать, что скачалось бы |
| `--native-only` / `--ytdlp-only` / `--auto` | источник URL (по умолчанию auto) |

### Как устроено

1. **Резолв.** Нативный Innertube-экстрактор спрашивает player API
   (клиент VISIONOS первым — его URL отдают файл целиком; ANDROID_VR/IOS/
   ANDROID останавливаются с 403 примерно после первого мегабайта, а WEB
   отвечает `UNPLAYABLE`). VISIONOS/ANDROID_VR теперь требуют ещё и
   `visitorData` — программа берёт его из первого ответа player API и
   повторяет запрос с ним. При неудаче нативного резолва — фолбэк на
   бинарь `yt-dlp` (сначала клиент visionos, потом дефолты yt-dlp).
   С `--native-only` yt-dlp не вызывается вообще.
2. **Скачивание.** Ограниченными Range-чанками по 10 MiB, с resume по
   `.part` и ретраями. Это важно: простые GET с googlevideo душит до
   черепашьей скорости (~100 с на 1.3 МБ по замеру), а ограниченные
   диапазоны идут на полном (3.4 МБ примерно за секунду).
3. **Конвертация и полка.** Аудио: ffmpeg перекодирует или копирует поток
   (если кодек уже совпадает) и пишет теги. Видео: оба потока скачиваются и
   склеиваются ffmpeg `-c copy` в контейнер по кодекам (mp4/webm/mkv, без
   перекодировки). Файл падает в `~/Music` с санитизированным именем по
   шаблону. Плейлисты нумеруются: `001 - Title`.

На части видео CDN транзиентно отдаёт 403 на целые семейства форматов —
инструмент тогда пробует следующий формат, потом другой источник.

Коды выхода: `0` всё ок, `1` что-то не удалось, `2` плохой флаг.

### Почему не yt-dlp?

Потому что это другой компромисс, а не замена. Замеры на одной машине
(дек. 2026, пик RSS через `getrusage`, медиана повторных запусков; цифры
ytdlp-go — **стрипнутая** релизная сборка):

| Метрика | ytdlp-go (стрипнутый) | yt-dlp |
|---|---|---|
| Размер на диске | **6.9 MiB**, один бинарь | 39.5 MiB бандл; 31.7 MiB Python-пакет + интерпретатор |
| Пик RAM, `--version` | ~5.5 MiB | ~49 MiB (Python), ~60 MiB (бандл) |
| Пик RAM, скачивание того же аудио-трека на 3.3 MiB | ~12 MiB | ~73 MiB (Python), ~84 MiB (бандл) |
| Пик RAM, скачивание видео 360p (склеенного) | ~37 MiB | ~72 MiB (Python, замерено) |
| Качество видео | самое высокое доступное до `--max-height` (1080p проверено сквозным скачиванием; выбор 4K проверен) | всё, включая перекодировку, субтитры и live |
| Поведение при 403 | автоматический обход: следующий формат/пара, потом другой источник — жёсткий отказ после всех попыток в тестах был редок | зависит от клиента/PO-токена; могут понадобиться аргументы player-client, куки, impersonation или обновление |
| Старт (`--version`, стеновое время) | ~3 мс | ~0.41 с (Python), ~0.95 с (бандл) |
| Язык и рантайм | **Go** — компилируется заранее в один статический бинарь, только стандартная библиотека; без интерпретатора и JS-рантайма | **Python 3** — нужен интерпретатор (или бандл); отдельным клиентам YouTube нужен ещё и JS-рантайм (Deno/Node) |
| Область | **только YouTube**: скачивание аудио и видео, плейлисты; больше ничего | 1000+ сайтов, видео, субтитры, live, всё |
| Когда YouTube меняет API | проект одного человека: правки списка клиентов и всяких `visitorData` — вручную и могут запаздывать | большой проект: ротация клиентов, PO-токены и фиксы обычно выходят быстро |
| Код в поставке | ~2.5 тыс. строк, 1 файл Go (+ тесты) | ~241 тыс. строк, 1044 `.py` файла (установленный пакет) |

Цифры RAM/старта/скачивания: медиана из 5 (старт) / 3 (аудио) /
2 (видео) запусков, yt-dlp 2026.12.06 (системная Python-установка) и
2026.12.12 (отдельный бандл), один и тот же трек itag-140 на 3.3 MiB для
обоих инструментов (аудио) и то же склеенное скачивание 360p (видео).
Сетевые времена плавают; RAM была стабильна от запуска к запуску. Строка
про 403 — по тестам автора: начальные 403 на одном семействе форматов
бывают, но автоматический обход на следующий формат/пару/источник обычно
находит отдаваемый поток, поэтому жёсткий отказ пользователь видит редко.

### Когда что брать

**Берите ytdlp-go**, если вы качаете только аудио и видео с YouTube и
хотите это маленьким: один бинарь на 6.9 MiB без установки Python,
~12 MiB пика RAM на скачивании аудио, ~3 мс старта в скриптах, мнение
по умолчанию (mp3 в `~/Music`, пронумерованные плейлисты) и 403,
которые автоматически обходятся по форматам и источникам, а не падают
вам в лицо. Годится и как мелкий компонент внутрь своих инструментов —
вместо того чтобы таскать бандл на 39.5 MiB ради одной задачи.

**Берите yt-dlp**, если нужно хоть что-то сверх обычного аудио/видео
с YouTube: другие сайты, субтитры, live, перекодировка и цепочки
постобработки, случаи с куками и PO-токенами, экзотические форматы —
или когда YouTube снова только что сломал экстрактор и нужен фикс
большого проекта первым. Именно это и покупают лишние ~32 MiB и
~60 MiB RAM — и для таких задач это просто правильный инструмент.

CLI намеренно знаком пользователям yt-dlp (`-o`, `-P`, `-x`,
`--audio-format`, `--playlist-items`) — вдохновлено yt-dlp, аффилиации нет.

### Дисклеймер

Проект **не аффилирован** с YouTube и проектом yt-dlp. Скачивание может
нарушать Условия использования YouTube и права правообладателей —
используйте на свой риск, только там и тогда, где это разрешено.
