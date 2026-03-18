#!/usr/bin/env -S uv run --script
# /// script
# requires-python = ">=3.11"
# dependencies = ["youtube-transcript-api"]
# ///

import sys

from youtube_transcript_api import YouTubeTranscriptApi


def main():
    if len(sys.argv) < 2:
        print("usage: yttranscript.py <video_id> [lang...]", file=sys.stderr)
        sys.exit(1)

    video_id = sys.argv[1]
    langs = sys.argv[2:] or ["en"]

    transcript = YouTubeTranscriptApi().fetch(video_id, languages=langs)
    for snippet in transcript:
        print(snippet.text)


if __name__ == "__main__":
    main()
