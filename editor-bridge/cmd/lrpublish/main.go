package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"github.com/mental1104/unimich/editor-bridge/selection"
	"log"
	"os"
	"strings"
	"time"
)

func main() {
	base := flag.String("base", "", "Unimich origin")
	dir := flag.String("dir", "", "Lightroom export directory")
	flag.Parse()
	if *dir == "" {
		log.Fatal("missing -dir")
	}
	input := bufio.NewScanner(os.Stdin)
	read := func() selection.Client {
		if !input.Scan() {
			log.Fatal("missing key on stdin")
		}
		c, e := selection.Connect(*base, strings.NewReader(input.Text()))
		if e != nil {
			log.Fatal(e)
		}
		return c
	}
	picker, publisher := read(), read()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	p, e := picker.PublishLightroom(ctx, publisher, *dir)
	if e != nil {
		log.Fatal(e)
	}
	json.NewEncoder(os.Stdout).Encode(p)
}
