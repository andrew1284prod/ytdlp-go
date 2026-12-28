# ytdlp-go

Собственный yt-dlp на Go, заточенный под **аудио**: скачать дорожку с
YouTube, при необходимости сконвертировать ffmpeg-ом, положить в `~/Music`.

## Сборка

```sh
go build -o ytdlp-go .
```

Нужны: `ffmpeg` (конвертация), опционально `yt-dlp` (фолбэк, если нативный
экстрактор не справился) и `mpv` (только для `--play`).

## Использование

```sh
# скачать mp3 в ~/Music (по умолчанию)
./ytdlp-go https://www.youtube.com/watch?v=dQw4w9WgXcQ

# без перекодировки: забрать поток как есть (m4a/opus)
./ytdlp-go --audio-format orig <url>

# другие форматы и качество
./ytdlp-go --audio-format opus --audio-quality 160k <url>
./ytdlp-go --audio-format flac <url>

# своя папка / шаблон имени
./ytdlp-go -P ~/Music/rock <url>
./ytdlp-go -o "%(uploader)s - %(title)s.%(ext)s" <url>

# плейлист целиком, или только часть
./ytdlp-go <playlist-url>
./ytdlp-go --playlist-items 1-3,5 <playlist-url>

# послушать без скачивания
./ytdlp-go --play <url>
```

Без аргументов — интерактивный режим: вставляй ссылки по одной на строку.

## Ключи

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

## Как устроено

- Резолвер по умолчанию: нативный Innertube (клиент VISIONOS первым —
  у ANDROID_VR googlevideo режет после первого мегабайта, у WEB/IOS
  `UNPLAYABLE`), при неудаче фолбэк на бинарь `yt-dlp` (в нём сначала
  visionos, потом дефолтные клиенты).
- Скачивание — ограниченными Range-чанками по 10 MiB: простые GET
  googlevideo душит до черепашьей скорости, а с чанками идёт на полном.
  Есть resume по `.part` и 3 ретрая.
- На части видео CDN отдаёт транзитные 403 на отдельных семействах
  форматов — инструмент пробует следующий формат, потом другой источник.
- Конвертация и теги — своим ffmpeg. Существующие файлы пропускаются.
- Код выхода: `0` всё ок, `1` что-то не удалось, `2` плохой флаг.

## English (short)

`ytdlp-go` is a small audio-focused YouTube downloader written in Go
(stdlib only, no dependencies). It resolves streams natively via the
Innertube API (VISIONOS client), falls back to the `yt-dlp` binary when
needed, downloads in bounded 10 MiB range chunks, and converts with
`ffmpeg`. Build: `go build -o ytdlp-go .`

## Дисклеймер

Проект **не аффилирован** с YouTube и проектом yt-dlp. Скачивание контента
может нарушать Условия использования YouTube и права правообладателей —
используйте на свой риск, только там и тогда, где это разрешено.

Not affiliated with YouTube or yt-dlp. Downloading may violate the YouTube
Terms of Service and copyright holders' rights; use at your own risk.
