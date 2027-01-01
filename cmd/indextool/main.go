package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"time"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	const usage = "usage: indextool verify | build (--first | --prev PATH --prev-sig PATH) | check-reserved --prev PATH --next PATH | check-immutable --prev PATH | check-icons (--first | --prev PATH | --added) | check-apps (--first | --prev PATH | --added) | check-packages (--first | --prev PATH | --added) | fetch-core | stage (--first | --prev PATH) --out DIR | summarize --out DIR | sign --out DIR"
	if len(args) == 0 {
		return errors.New(usage)
	}

	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	var first, added bool
	var prev, prevSig, next, out string
	switch args[0] {
	case "build":
		flags.BoolVar(&first, "first", false, "build the first directory")
		flags.StringVar(&prev, "prev", "", "previous directory")
		flags.StringVar(&prevSig, "prev-sig", "", "previous directory signature")
	case "check-reserved":
		flags.StringVar(&prev, "prev", "", "previous directory")
		flags.StringVar(&next, "next", "", "new directory")
	case "check-immutable":
		flags.StringVar(&prev, "prev", "", "previous directory")
	case "check-icons", "check-apps", "check-packages":
		flags.BoolVar(&first, "first", false, "check all releases")
		flags.StringVar(&prev, "prev", "", "previous directory")
		flags.BoolVar(&added, "added", false, "read added name/version pairs from stdin")
	case "stage":
		flags.BoolVar(&first, "first", false, "stage all releases")
		flags.StringVar(&prev, "prev", "", "previous directory")
		flags.StringVar(&out, "out", "", "staging directory")
	case "summarize", "sign":
		flags.StringVar(&out, "out", "", "staging directory")
	case "verify", "fetch-core":
	default:
		return errors.New(usage)
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New(usage)
	}

	switch args[0] {
	case "verify":
		_, _, err := loadSources(".")
		return err
	case "build":
		if (first && (prev != "" || prevSig != "")) || (!first && (prev == "" || prevSig == "")) {
			return errors.New(usage)
		}
		index, err := buildIndex(".", prev, prevSig, time.Now())
		if err != nil {
			return err
		}
		return writeJSON("index.json", index)
	case "check-reserved":
		if prev == "" || next == "" {
			return errors.New(usage)
		}
		previous, err := readReserved(prev)
		if err != nil {
			return err
		}
		current, err := readReserved(next)
		if err != nil {
			return err
		}
		return checkReserved(previous, current)
	case "check-immutable":
		if prev == "" {
			return errors.New(usage)
		}
		return checkImmutable(".", prev)
	case "check-icons", "check-apps", "check-packages":
		if (first && prev != "") || (added && (first || prev != "")) || (!first && !added && prev == "") {
			return errors.New(usage)
		}
		releases, err := addedReleases(".", prev)
		if err != nil {
			return err
		}
		if added {
			selected, err := readAdded(os.Stdin)
			if err != nil {
				return err
			}
			filtered := releases[:0]
			for _, release := range releases {
				if selected[release.releaseID] {
					filtered = append(filtered, release)
				}
			}
			releases = filtered
		}
		fetcher := newPackageFetcher("https://github.com")
		switch args[0] {
		case "check-apps":
			return fetcher.checkApps(releases)
		case "check-packages":
			return fetcher.checkPackages(releases, true)
		}
		return fetcher.checkIcons(releases)
	case "fetch-core":
		return newPackageFetcher("https://github.com").fetchCore(".")
	case "stage":
		if out == "" || first == (prev != "") {
			return errors.New(usage)
		}
		return newPackageFetcher("https://github.com").stage(".", prev, out)
	case "summarize":
		if out == "" {
			return errors.New(usage)
		}
		return newPackageFetcher("https://github.com").summarize(".", "index.json", out)
	case "sign":
		if out == "" {
			return errors.New(usage)
		}
		return signIndex(".", out)
	}
	return errors.New(usage)
}
