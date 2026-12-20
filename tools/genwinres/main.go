// Command genwinres writes rsrc_windows_amd64.syso: the Windows resources that
// `go build` links into eGNnet.exe automatically (Go picks up *.syso files in
// the main package). It embeds:
//
//   - the application icon (winres/icon.png) shown in Explorer, the taskbar and
//     the window title bar;
//   - an application manifest (per-monitor DPI awareness so text is crisp on
//     scaled displays, modern common controls for message boxes, runs as the
//     invoking user — never asks for admin rights);
//   - version information shown in the file's Properties → Details tab.
//
// Run from the repository root:  go run ./tools/genwinres [-version 0.4.0] [-ico dist/eGNnet.ico]
// CI runs it before every Windows build so the file details match the release.
package main

import (
	"flag"
	"image"
	_ "image/png"
	"log"
	"os"
	"strconv"
	"strings"

	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"
)

// IconID is the resource ID the native window loads its icon from (ui_windows.go).
const IconID = 1

func main() {
	ver := flag.String("version", "", "version for the file details (default: contents of VERSION)")
	out := flag.String("o", "rsrc_windows_amd64.syso", "output .syso file")
	ico := flag.String("ico", "", "also write the icon as an .ico file (used by the installer)")
	flag.Parse()

	if *ver == "" {
		b, err := os.ReadFile("VERSION")
		if err != nil {
			log.Fatalf("read VERSION: %v", err)
		}
		*ver = strings.TrimSpace(string(b))
	}

	f, err := os.Open("winres/icon.png")
	if err != nil {
		log.Fatal(err)
	}
	img, _, err := image.Decode(f)
	f.Close()
	if err != nil {
		log.Fatalf("decode icon: %v", err)
	}
	icon, err := winres.NewIconFromResizedImage(img, []int{256, 64, 48, 32, 24, 16})
	if err != nil {
		log.Fatalf("icon: %v", err)
	}

	if *ico != "" {
		if err := writeICO(icon, *ico); err != nil {
			log.Fatalf("write %s: %v", *ico, err)
		}
		log.Printf("wrote %s", *ico)
	}

	rs := &winres.ResourceSet{}
	if err := rs.SetIcon(winres.ID(IconID), icon); err != nil {
		log.Fatal(err)
	}

	rs.SetManifest(winres.AppManifest{
		Identity:            winres.AssemblyIdentity{Name: "eGNnet", Version: numeric(*ver)},
		Description:         "eGNnet - Grama Niladhari Records",
		Compatibility:       winres.Win7AndAbove,
		ExecutionLevel:      winres.AsInvoker,
		DPIAwareness:        winres.DPIPerMonitorV2,
		UseCommonControlsV6: true,
		LongPathAware:       true,
	})

	n := numeric(*ver)
	vi := version.Info{FileVersion: n, ProductVersion: n}
	for k, v := range map[string]string{
		version.ProductName:      "eGNnet",
		version.FileDescription:  "eGNnet - Grama Niladhari Records",
		version.ProductVersion:   *ver,
		version.FileVersion:      *ver,
		version.OriginalFilename: "eGNnet.exe",
		version.InternalName:     "eGNnet",
		version.LegalCopyright:   "Licensed under the Apache License 2.0",
	} {
		if err := vi.Set(0, k, v); err != nil {
			log.Fatal(err)
		}
	}
	rs.SetVersionInfo(vi)

	w, err := os.Create(*out)
	if err != nil {
		log.Fatal(err)
	}
	if err := rs.WriteObject(w, winres.ArchAMD64); err != nil {
		log.Fatal(err)
	}
	if err := w.Close(); err != nil {
		log.Fatal(err)
	}
	log.Printf("wrote %s (version %s)", *out, *ver)
}

func writeICO(icon *winres.Icon, path string) error {
	w, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := icon.SaveICO(w); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}

// numeric turns "0.4.0-dev+abc.12" into [0 4 0 0] for the binary version fields.
func numeric(s string) [4]uint16 {
	var v [4]uint16
	s = strings.SplitN(strings.SplitN(s, "-", 2)[0], "+", 2)[0]
	for i, p := range strings.Split(s, ".") {
		if i > 3 {
			break
		}
		n, _ := strconv.Atoi(p)
		v[i] = uint16(n)
	}
	return v
}
