package main

import (
	"flag"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/abdusco/youtube_transcript/ytranscript"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	var lang string
	flag.StringVar(&lang, "lang", "en", `Language code (e.g. "en", "tr"), or "auto" to use the first auto-generated language`)
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "ytr is a CLI that fetches YouTube video transcripts.")
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: %s [flags] <video-id>\n\nFlags:\n", flag.CommandLine.Name())
		flag.PrintDefaults()
	}
	flag.Parse()

	if flag.NArg() < 1 {
		flag.Usage()
		return fmt.Errorf("video ID is required")
	}
	videoID, err := ytranscript.ParseVideoID(flag.Arg(0))
	if err != nil {
		return err
	}

	session, err := ytranscript.NewSession(videoID)
	if err != nil {
		return err
	}

	langCode, err := resolveLanguage(session, lang)
	if err != nil {
		return err
	}

	t, err := session.Fetch(langCode)
	if err != nil {
		return err
	}

	fmt.Println(t.Text())
	return nil
}

// resolveLanguage maps the -lang flag value to a concrete language code.
// "auto" picks the first auto-generated language.
// Any other code is used as-is; if not found, falls back to the first auto-generated language.
func resolveLanguage(session *ytranscript.Session, lang string) (string, error) {
	langs := session.Languages()

	if lang == "auto" {
		for _, l := range langs {
			if l.IsGenerated {
				return l.Code, nil
			}
		}
		return "", fmt.Errorf("no auto-generated language available")
	}

	for _, l := range langs {
		if l.Code == lang {
			return lang, nil
		}
	}

	printLanguageTable(langs)
	return "", fmt.Errorf("language %q not available", lang)
}

func printLanguageTable(langs []ytranscript.Language) {
	w := tabwriter.NewWriter(os.Stderr, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "CODE\tNAME\tGENERATED\tTRANSLATION")
	for _, l := range langs {
		fmt.Fprintf(w, "%s\t%s\t%v\t%v\n", l.Code, l.Name, l.IsGenerated, l.IsTranslation)
	}
	w.Flush()
}
