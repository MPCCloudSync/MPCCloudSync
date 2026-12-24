// Mksite builds the website (docs/*.html, sitemap.xml and robots.txt) from the page bodies in docs/src, and from
// docs/latest.json, which says what the newest public version is: the download link is that version's zip.
// Run it from the repository's top folder: go run ./cmd/mksite. build.sh runs it for each release.
package main

import (
	"encoding/json"
	"fmt"
	"html"
	"log"
	"os"
	"path/filepath"
	"strings"
)

const (
	site   = "https://mpccloudsync.com/"
	repo   = "https://github.com/MPCCloudSync/MPCCloudSync"
	donate = "https://paypal.me/AndrewJoncas"
)

// pages are the ones in the menu at the top. The install page keeps the address it had as the setup guide, because
// installed versions show it. The license and privacy pages are linked from the bottom of each page: Google
// needs the home page to link to the privacy policy, and its address is registered with Google and Microsoft.
var pages = [][2]string{{"index.html", "Home"}, {"setup.html", "Install"}, {"manual.html", "User manual"}}

// page is one page. root is what links and pictures start with: "" beside them, and "/" on the missing-page page,
// which GitHub Pages shows at any address.
func page(name, title, desc, body, root string) string {
	var nav strings.Builder
	for _, p := range pages {
		on := ""
		if p[0] == name {
			on = ` class="on" aria-current="page"`
		}
		fmt.Fprintf(&nav, `<a href="%s%s"%s>%s</a>`, root, p[0], on, p[1])
	}
	fmt.Fprintf(&nav, `<a href="%s">GitHub</a>`, repo)
	t, d := html.EscapeString(title), html.EscapeString(desc)
	meta := `<meta name="robots" content="noindex">`
	if name != "404.html" {
		addr := site + strings.TrimSuffix(name, "index.html")
		meta = `<link rel="canonical" href="` + addr + `">
<meta property="og:type" content="website"><meta property="og:site_name" content="MPC Cloud Sync"><meta property="og:url" content="` + addr + `">
<meta property="og:title" content="` + t + `"><meta property="og:description" content="` + d + `">
<meta property="og:image" content="` + site + `assets/share.png"><meta property="og:image:width" content="1200"><meta property="og:image:height" content="630">
<meta property="og:image:alt" content="MPC Cloud Sync: OneDrive and Google Drive on your Akai MPC"><meta name="twitter:card" content="summary_large_image">`
	}
	// every screenshot is 1280x800: saying so keeps the page from jumping as they load
	body = strings.ReplaceAll(body, `<img class="shot`, `<img width="1280" height="800" class="shot`)
	if name == "manual.html" || name == "setup.html" {
		body = strings.ReplaceAll(body, `<img width=`, `<img loading="lazy" width=`)
	}
	return `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>` + t + `</title><meta name="description" content="` + d + `">
` + meta + `
<link rel="icon" href="` + root + `assets/favicon.png"><link rel="stylesheet" href="` + root + `assets/site.css"></head>
<body><header><div class="bar"><a href="` + root + `index.html" aria-label="MPC Cloud Sync home page"><img src="` + root + `assets/logo.png" alt=""></a><a class="name" href="` + root + `index.html">MPC Cloud Sync</a><nav>` + nav.String() + `</nav></div></header>
<main>
` + body + `
</main>
<footer><div>MPC Cloud Sync is free, open-source software. It comes without a warranty, and you use it at your own risk. It isn't made by or affiliated with Akai Professional, inMusic, Microsoft or Google. <a href="` + root + `license.html">License and warranty</a> · <a href="` + root + `privacy.html">Privacy policy</a> · <a href="` + repo + `/issues">Questions and problems</a> · <a href="` + donate + `">Donate</a></div></footer>
<script src="` + root + `assets/copy.js" defer></script>
</body></html>
`
}

// latest is the newest public version and its zip, from docs/latest.json.
func latest(docs string) (version, zip string, err error) {
	b, err := os.ReadFile(filepath.Join(docs, "latest.json"))
	if err != nil {
		return "", "", err
	}
	var l struct {
		Version   string
		Downloads map[string]struct{ URL string }
	}
	if err := json.Unmarshal(b, &l); err != nil {
		return "", "", fmt.Errorf("latest.json: %w", err)
	}
	zip = l.Downloads["armv7"].URL
	if l.Version == "" || !strings.HasSuffix(zip, "-"+l.Version+".zip") || l.Downloads["aarch64"].URL != zip {
		return "", "", fmt.Errorf("latest.json: no zip of version %q for both kinds of MPC", l.Version)
	}
	return l.Version, zip, nil
}

func main() {
	log.SetFlags(0)
	files, err := build("docs")
	if err != nil {
		log.Fatal(err)
	}
	for name, s := range files {
		if err := os.WriteFile(filepath.Join("docs", name), []byte(s), 0o644); err != nil {
			log.Fatal(err)
		}
		fmt.Println("wrote docs/" + name)
	}
}

// build makes every file of the website from the sources in the folder docs: name to content.
func build(docs string) (map[string]string, error) {
	version, zip, err := latest(docs)
	if err != nil {
		return nil, err
	}
	bodies, _ := filepath.Glob(filepath.Join(docs, "src", "*.body.html"))
	if len(bodies) == 0 {
		return nil, fmt.Errorf("no pages in %s/src: run this from the repository's top folder", docs)
	}
	out := map[string]string{}
	for _, f := range bodies {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		head, body, ok := strings.Cut(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n---\n")
		if !ok {
			return nil, fmt.Errorf("%s: no --- after the title and description", f)
		}
		meta := map[string]string{}
		for _, l := range strings.Split(strings.TrimSpace(head), "\n") {
			k, v, _ := strings.Cut(l, ": ")
			meta[k] = v
		}
		name, root := strings.Replace(filepath.Base(f), ".body", "", 1), ""
		if name == "404.html" {
			root = "/"
		}
		fill := strings.NewReplacer("{REPO}", repo, "{DONATE}", donate, "{ZIP}", zip, "{VERSION}", version)
		out[name] = page(name, meta["title"], meta["description"], fill.Replace(body), root)
	}
	var m strings.Builder
	m.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<urlset xmlns=\"http://www.sitemaps.org/schemas/sitemap/0.9\">\n")
	for _, p := range append(pages, [2]string{"license.html"}, [2]string{"privacy.html"}) {
		m.WriteString("  <url><loc>" + site + strings.TrimSuffix(p[0], "index.html") + "</loc></url>\n")
	}
	out["sitemap.xml"] = m.String() + "</urlset>\n"
	out["robots.txt"] = "User-agent: *\nAllow: /\nSitemap: " + site + "sitemap.xml\n"
	return out, nil
}
