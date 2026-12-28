# ytdlp-go

[![CI](https://github.com/andrew1284prod/ytdlp-go/actions/workflows/ci.yml/badge.svg)](https://github.com/andrew1284prod/ytdlp-go/actions/workflows/ci.yml)

**English** | [Русский](#русский)

An audio-only YouTube downloader in Go. It downloads the audio track,
converts it with ffmpeg when needed, writes title/artist tags and puts the
file into `~/Music`. Small, opinionated, and deliberately *not* yt-dlp —
see [Why not yt-dlp](#why-not-yt-dlp).

## Build

Requirements: Go 1.22+ to build. At runtime: `ffmpeg` for conversion
(not needed for `--audio-format orig`), `yt-dlp` only as an optional
fallback resolver, `mpv` only for `--play`.

```sh
git clone https://github.com/andrew1284prod/ytdlp-go.git
cd ytdlp-go
go build -o ytdlp-go .
# smaller release build (~7 MB instead of ~10 MB):
go build -ldflags="-s -w" -o ytdlp-go .
```

Zero third-party Go dependencies: standard library only.

## Usage

```sh
# download mp3 into ~/Music (the default)
./ytdlp-go https://www.youtube.com/watch?v=dQw4w9WgXcQ

# keep the source stream as-is, no re-encoding (m4a/opus)
./ytdlp-go --audio-format orig <url>

# other formats and quality
./ytdlp-go --audio-format opus --audio-quality 160k <url>
./ytdlp-go --audio-format flac <url>

# custom directory / filename template
./ytdlp-go -P ~/Music/rock <url>
./ytdlp-go -o "%(uploader)s - %(title)s.%(ext)s" <url>

# whole playlist, or just part of it
./ytdlp-go <playlist-url>
./ytdlp-go --playlist-items 1-3,5 <playlist-url>

# listen instead of downloading
./ytdlp-go --play <url>
```

With no arguments it starts in interactive mode: paste links one per line.

## Options

| Option | What it does |
|---|---|
| `--audio-format` | `mp3` (default) \| `m4a` \| `opus` \| `flac` \| `wav` \| `orig` |
| `--audio-quality` | `0-10` (0 = best) or a bitrate: `320k`, `128k` |
| `-o, --output` | filename template: `%(title)s`, `%(id)s`, `%(uploader)s`, `%(ext)s`, `%(duration)s`, `%(playlist_index)s` |
| `-P, --paths` | output directory (default `~/Music`) |
| `-f, --format` | specific format id (`251`, `140`) or `bestaudio` |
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
   track (VISIONOS client first — its URLs are served at full speed; WEB/IOS
   answer `UNPLAYABLE`, ANDROID_VR URLs die with 403 after the first MiB).
   If that fails, it falls back to the `yt-dlp` binary (VISIONOS client
   first, then yt-dlp's defaults). With `--native-only`, `yt-dlp` is never
   invoked.
2. **Download.** In bounded 10 MiB Range chunks, with resume from `.part`
   and retries. This matters: plain GETs from googlevideo get throttled to
   a crawl (~100 s for 1.3 MB measured), bounded ranges run at full speed
   (3.4 MB in ~1 s).
3. **Convert & shelve.** ffmpeg re-encodes or stream-copies (when the codec
   already matches), writes metadata tags, and the file lands in `~/Music`
   with a sanitized template name. Playlists are numbered `001 - Title`.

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
| Peak RAM, downloading the same 3.3 MiB track | ~12 MiB | ~73 MiB (Python), ~84 MiB (bundle) |
| Startup (`--version` wall time) | ~3 ms | ~0.41 s (Python), ~0.95 s (bundle) |
| Runtime / dependencies | none (static Go); ffmpeg only for conversion | Python 3; ffmpeg for merging/extraction |
| Scope | YouTube audio only, by design | 1000+ sites, video, subtitles, everything |
| Code shipped | ~1.9k lines, 1 Go file (+ tests) | ~241k lines, 1044 `.py` files (installed package) |

RAM/startup/download numbers: median of 5 (startup) / 3 (download) runs,
yt-dlp 2026.12.06 (system Python install) and 2026.12.12 (standalone
bundle), same 3.3 MiB itag-140 track for both tools. Network timings vary;
RAM figures were stable across runs.

The philosophy differs too: opinionated defaults (mp3 into `~/Music`,
numbered playlists) instead of a universal extractor framework. If you
need 1000+ sites, use yt-dlp — seriously.

The CLI deliberately feels familiar to yt-dlp users (`-o`, `-P`, `-x`,
`--audio-format`, `--playlist-items`) — inspired by yt-dlp, not affiliated
with it.

## Disclaimer

Not affiliated with YouTube or the yt-dlp project. Downloading may violate
the YouTube Terms of Service and copyright holders' rights — use at your
own risk, only where allowed.

---

## Русский

Аудио-скачивалка с YouTube на Go. Качает аудиодорожку, при необходимости
конвертирует её ffmpeg-ом, пишет теги title/artist и кладёт файл в
`~/Music`. Маленькая, с мнением, и намеренно *не* yt-dlp — см.
[«Почему не yt-dlp»](#почему-не-yt-dlp).

### Сборка

Нужно: Go 1.22+ для сборки. В рантайме: `ffmpeg` для конвертации (не нужен
при `--audio-format orig`), `yt-dlp` только как опциональный фолбэк,
`mpv` только для `--play`.

```sh
git clone https://github.com/andrew1284prod/ytdlp-go.git
cd ytdlp-go
go build -o ytdlp-go .
# компактная релизная сборка (~7 МБ вместо ~10 МБ):
go build -ldflags="-s -w" -o ytdlp-go .
```

Внешних Go-зависимостей ноль: только стандартная библиотека.

### Использование

```sh
# скачать mp3 в ~/Music (по умолчанию)
./ytdlp-go https://www.youtube.com/watch?v=dQw4w9WgXcQ

# поток как есть, без перекодировки (m4a/opus)
./ytdlp-go --audio-format orig <url>

# другие форматы и качество
./ytdlp-go --audio-format opus --audio-quality 160k <url>
./ytdlp-go --audio-format flac <url>

# своя папка / шаблон имени
./ytdlp-go -P ~/Music/rock <url>
./ytdlp-go -o "%(uploader)s - %(title)s.%(ext)s" <url>

# плейлист целиком или только часть
./ytdlp-go <playlist-url>
./ytdlp-go --playlist-items 1-3,5 <playlist-url>

# послушать вместо скачивания
./ytdlp-go --play <url>
```

Без аргументов — интерактивный режим: вставляй ссылки по одной на строку.

### Ключи

| Ключ | Что делает |
|---|---|
| `--audio-format` | `mp3` (по умолчанию) \| `m4a` \| `opus` \| `flac` \| `wav` \| `orig` |
| `--audio-quality` | `0-10` (0 = лучше) или битрейт: `320k`, `128k` |
| `-o, --output` | шаблон имени: `%(title)s`, `%(id)s`, `%(uploader)s`, `%(ext)s`, `%(duration)s`, `%(playlist_index)s` |
| `-P, --paths` | папка (по умолчанию `~/Music`) |
| `-f, --format` | конкретный format id (`251`, `140`) или `bestaudio` |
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
   (клиент VISIONOS первым — его URL отдают на полной скорости; WEB/IOS
   отвечают `UNPLAYABLE`, URL от ANDROID_VR дохнут с 403 после первого
   мегабайта). При неудаче — фолбэк на бинарь `yt-dlp` (сначала клиент
   visionos, потом дефолты yt-dlp). С `--native-only` yt-dlp не вызывается
   вообще.
2. **Скачивание.** Ограниченными Range-чанками по 10 MiB, с resume по
   `.part` и ретраями. Это важно: простые GET с googlevideo душит до
   черепашьей скорости (~100 с на 1.3 МБ по замеру), а ограниченные
   диапазоны идут на полном (3.4 МБ примерно за секунду).
3. **Конвертация и полка.** ffmpeg перекодирует или копирует поток (если
   кодек уже совпадает), пишет теги, файл падает в `~/Music` с санитизированным
   именем по шаблону. Плейлисты нумеруются: `001 - Title`.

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
| Пик RAM, скачивание того же трека на 3.3 MiB | ~12 MiB | ~73 MiB (Python), ~84 MiB (бандл) |
| Старт (`--version`, стеновое время) | ~3 мс | ~0.41 с (Python), ~0.95 с (бандл) |
| Рантайм / зависимости | нет (статический Go); ffmpeg только для конвертации | Python 3; ffmpeg для склейки/извлечения |
| Область | только аудио с YouTube, по дизайну | 1000+ сайтов, видео, субтитры, всё |
| Код в поставке | ~1.9 тыс. строк, 1 файл Go (+ тесты) | ~241 тыс. строк, 1044 `.py` файла (установленный пакет) |

Цифры RAM/старта/скачивания: медиана из 5 (старт) / 3 (скачивание)
запусков, yt-dlp 2026.12.06 (системная Python-установка) и 2026.12.12
(отдельный бандл), один и тот же трек itag-140 на 3.3 MiB для обоих
инструментов. Сетевые времена плавают; RAM была стабильна от запуска
к запуску.

Философия тоже другая: мнение по умолчанию (mp3 в `~/Music`,
пронумерованные плейлисты) вместо универсального экстракторного
фреймворка. Нужно 1000+ сайтов — берите yt-dlp, серьёзно.

CLI намеренно знаком пользователям yt-dlp (`-o`, `-P`, `-x`,
`--audio-format`, `--playlist-items`) — вдохновлено yt-dlp, аффилиации нет.

### Дисклеймер

Проект **не аффилирован** с YouTube и проектом yt-dlp. Скачивание может
нарушать Условия использования YouTube и права правообладателей —
используйте на свой риск, только там и тогда, где это разрешено.
