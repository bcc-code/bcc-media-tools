// exportcheck runs the export pipeline's own data step (bcc-media-flows
// GetDataForExport, the first activity of VXExport) against Vidispine for a
// saved cut, without starting a workflow or rendering anything. It shows how
// the pipeline reads the cut: clips, source and sequence in/out, files, audio
// per language, warnings and the resolutions the Export form would offer.
//
// Read-only. Credentials come from backend/.env and are never printed.
//
// usage (from backend/): go run ./scripts/rce/exportcheck [-lang nor,eng] VX-123 [VX-456 ...]
package main

import (
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/bcc-code/bcc-media-flows/services/vidispine"
	"github.com/bcc-code/bcc-media-flows/services/vidispine/vsapi"
	"github.com/bcc-code/bcc-media-flows/services/vidispine/vscommon"
	"github.com/joho/godotenv"
)

type config struct{ baseURL, username, password string }

func (c config) BaseURL() string  { return c.baseURL }
func (c config) Username() string { return c.username }
func (c config) Password() string { return c.password }

func main() {
	langs := flag.String("lang", "", "comma-separated languages to export (default: the item's languages_to_export)")
	flag.Parse()
	_ = godotenv.Load()

	client := vsapi.NewClient(config{
		baseURL:  os.Getenv("VIDISPINE_BASE_URL"),
		username: os.Getenv("VIDISPINE_USERNAME"),
		password: os.Getenv("VIDISPINE_PASSWORD"),
	})

	var languages []string
	if *langs != "" {
		languages = strings.Split(*langs, ",")
	}

	failed := false
	for _, vxid := range flag.Args() {
		if err := check(client, vxid, languages); err != nil {
			fmt.Printf("%s: ERROR %v\n\n", vxid, err)
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
}

func check(client *vsapi.Client, vxid string, languages []string) error {
	meta, err := client.GetMetadata(vxid)
	if err != nil {
		return err
	}
	fmt.Printf("== %s %q  sequence_size=%s  languages_to_export=%v\n", vxid,
		meta.Get(vscommon.FieldTitle, ""), meta.Get(vscommon.FieldSequenceSize, "0"),
		meta.GetArray(vscommon.FieldLangsToExport))

	data, err := vidispine.GetDataForExport(client, vxid, languages, nil, "", false)
	if err != nil {
		return err
	}
	fmt.Printf("title=%q safe=%q original_lang=%s\n", data.Title, data.SafeTitle, data.OriginalLanguage)

	total := 0.0
	for i, c := range data.Clips {
		total += c.OutSeconds - c.InSeconds
		fmt.Printf("clip %d %s  source %s-%s  sequence %s-%s  video=%s\n", i+1, c.VXID,
			tc(c.InSeconds), tc(c.OutSeconds), tc(c.SequenceIn), tc(c.SequenceOut), c.VideoFile)
		keys := make([]string, 0, len(c.AudioFiles))
		for k := range c.AudioFiles {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			a := c.AudioFiles[k]
			fmt.Printf("    audio %s: %s streams=%d\n", k, a.File, len(a.Streams))
		}
		fmt.Printf("    subtitles=%d\n", len(c.SubtitleFiles))
	}
	fmt.Printf("total %s, %d clips\n", tc(total), len(data.Clips))
	for _, w := range data.Warnings {
		fmt.Printf("warning: %s\n", w)
	}

	res, err := client.GetResolutions(vxid)
	if err != nil {
		fmt.Printf("resolutions: ERROR %v\n", err)
	} else {
		fmt.Printf("resolutions offered: %v\n", res)
	}
	fmt.Println()
	return nil
}

func tc(s float64) string {
	h := int(s) / 3600
	m := int(s) / 60 % 60
	return fmt.Sprintf("%02d:%02d:%06.3f", h, m, s-float64(h*3600+m*60))
}
