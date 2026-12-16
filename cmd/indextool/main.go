package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	const usage = "usage: indextool verify | build (--first | --prev PATH --prev-sig PATH) | check-reserved --prev PATH --next PATH | sign"
	if len(args) == 0 {
		return errors.New(usage)
	}

	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	var first bool
	var prev, prevSig, next string
	switch args[0] {
	case "build":
		flags.BoolVar(&first, "first", false, "build the first directory")
		flags.StringVar(&prev, "prev", "", "previous directory")
		flags.StringVar(&prevSig, "prev-sig", "", "previous directory signature")
	case "check-reserved":
		flags.StringVar(&prev, "prev", "", "previous directory")
		flags.StringVar(&next, "next", "", "new directory")
	case "verify", "sign":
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
		index, err := buildIndex(".", prev, prevSig)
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
	case "sign":
		return signIndex(".")
	}
	return errors.New(usage)
}
