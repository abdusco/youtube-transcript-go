# youtube_transcript

Fetch YouTube video transcripts from the command line or as a Go library. No API key required.

Inspired by https://github.com/jdepoix/youtube-transcript-api

## CLI

```
go install github.com/abdusco/youtube_transcript@latest
```

```
Usage: youtube_transcript [flags] <video-id-or-url>

Flags:
  -lang string
        Language code (e.g. "en", "tr"), or "auto" for first auto-generated (default "en")
```

The argument accepts a video ID or any YouTube URL format:

```sh
youtube_transcript dQw4w9WgXcQ
youtube_transcript 'https://www.youtube.com/watch?v=dQw4w9WgXcQ'
youtube_transcript 'https://youtu.be/dQw4w9WgXcQ'
youtube_transcript -lang auto 'https://www.youtube.com/shorts/dQw4w9WgXcQ'
```

If the requested language is unavailable, available languages are printed to stderr.

## Library

```go
import "github.com/abdusco/youtube_transcript/ytranscript"

session, err := ytranscript.NewSession(videoID)

// list available languages
for _, l := range session.Languages() {
    fmt.Println(l.Code, l.Name, l.IsGenerated, l.IsTranslation)
}

// fetch transcript
t, err := session.Fetch("en")
fmt.Println(t.Text())
```

`NewSession` fetches player metadata once; `Languages` and `Fetch` reuse it without extra requests.

`Fetch` accepts a language code. For translation languages, it automatically uses YouTube's translation feature (`&tlang=`). Returns `ytranscript.ErrBlocked` if YouTube rate-limits the request.
