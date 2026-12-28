package picker

import (
	"path"
	"strings"
)

// icon is a Nerd Font glyph and its colour.
type icon struct{ glyph, color string }

// iconsByName holds the icons for well-known file names. The glyphs and
// colours of common file types follow nvim-web-devicons.
var iconsByName = map[string]icon{
	"makefile":           {"\ue779", "#6d8086"},
	"dockerfile":         {"\U000f0868", "#458ee6"},
	"license":            {"\ue60a", "#d0bf41"},
	"readme.md":          {"\U000f00ba", "#ededed"},
	"go.mod":             {"\ue627", "#519aba"},
	"go.sum":             {"\ue627", "#519aba"},
	"flake.nix":          {"\uf313", "#7ebae4"},
	"flake.lock":         {"\uf313", "#7ebae4"},
	"package.json":       {"\ue71e", "#e8274b"},
	"cargo.toml":         {"\ue7a8", "#dea584"},
	".gitignore":         {"\ue702", "#f54d27"},
	"build.zig":          {"\ue6a9", "#f69a1b"},
	"build.zig.zon":      {"\ue6a9", "#f69a1b"},
	"init.lua":           {"\ue620", "#51a0cf"},
	".envrc":             {"\uf462", "#faf743"},
	"justfile":           {"\uf0ad", "#6d8086"},
	"claude.md":          {"\U000f00ba", "#d97757"},
	"skill.md":           {"\U000f00ba", "#d97757"},
	"docker-compose.yml": {"\U000f0868", "#458ee6"},
}

// iconsByExt holds the icons for file extensions.
var iconsByExt = map[string]icon{
	"go":      {"\ue627", "#519aba"},
	"lua":     {"\ue620", "#51a0cf"},
	"zig":     {"\ue6a9", "#f69a1b"},
	"rs":      {"\ue7a8", "#dea584"},
	"py":      {"\ue606", "#ffbc03"},
	"js":      {"\ue60c", "#cbcb41"},
	"mjs":     {"\ue60c", "#f1e05a"},
	"ts":      {"\ue628", "#519aba"},
	"tsx":     {"\ue7ba", "#1354bf"},
	"jsx":     {"\ue625", "#20c2e3"},
	"json":    {"\ue60b", "#cbcb41"},
	"jsonl":   {"\ue60b", "#cbcb41"},
	"md":      {"\uf48a", "#dddddd"},
	"nix":     {"\uf313", "#7ebae4"},
	"sh":      {"\ue795", "#4d5a5e"},
	"bash":    {"\ue795", "#89e051"},
	"zsh":     {"\ue795", "#89e051"},
	"fish":    {"\ue795", "#4d5a5e"},
	"c":       {"\ue61e", "#599eff"},
	"h":       {"\uf0fd", "#a074c4"},
	"cpp":     {"\ue61d", "#519aba"},
	"hpp":     {"\uf0fd", "#a074c4"},
	"java":    {"\ue738", "#cc3e44"},
	"kt":      {"\ue634", "#7f52ff"},
	"swift":   {"\ue755", "#e37933"},
	"rb":      {"\ue791", "#701516"},
	"php":     {"\ue608", "#a074c4"},
	"html":    {"\ue736", "#e44d26"},
	"css":     {"\ue749", "#42a5f5"},
	"scss":    {"\ue603", "#f55385"},
	"yaml":    {"\ue6a8", "#6d8086"},
	"yml":     {"\ue6a8", "#6d8086"},
	"toml":    {"\ue6b2", "#9c4221"},
	"sql":     {"\ue706", "#dad8d8"},
	"vim":     {"\ue62b", "#019833"},
	"txt":     {"\U000f0219", "#89e051"},
	"log":     {"\U000f0331", "#dddddd"},
	"lock":    {"\ue672", "#bbbbbb"},
	"png":     {"\ue60d", "#a074c4"},
	"jpg":     {"\ue60d", "#a074c4"},
	"jpeg":    {"\ue60d", "#a074c4"},
	"gif":     {"\ue60d", "#a074c4"},
	"svg":     {"\U000f0721", "#ffb13b"},
	"pdf":     {"\ue67d", "#b30b00"},
	"zip":     {"\uf410", "#eca517"},
	"gz":      {"\uf410", "#eca517"},
	"tar":     {"\uf410", "#eca517"},
	"diff":    {"\ue728", "#41535b"},
	"patch":   {"\ue728", "#41535b"},
	"conf":    {"\ue615", "#6d8086"},
	"ini":     {"\ue615", "#6d8086"},
	"env":     {"\uf462", "#faf743"},
	"proto":   {"\ue6b1", "#ffb13b"},
	"graphql": {"\ue662", "#e535ab"},
	"ex":      {"\ue62d", "#a074c4"},
	"exs":     {"\ue62d", "#a074c4"},
	"hs":      {"\ue61f", "#a074c4"},
	"ml":      {"\ue67a", "#e37933"},
	"el":      {"\ue632", "#8172be"},
	"tf":      {"\ue69a", "#5f43e9"},
	"vue":     {"\ue6a0", "#8dc149"},
	"svelte":  {"\ue697", "#ff3e00"},
	"dart":    {"\ue798", "#03589c"},
	"r":       {"\U000f07d4", "#2266ba"},
	"cs":      {"\U000f031b", "#596706"},
	"xml":     {"\U000f05c0", "#e37933"},
}

// defaultIcon is used for files with no icon of their own.
var defaultIcon = icon{"\uf15b", "#6d8086"}

// Icon returns the Nerd Font glyph and colour for the file at p. It looks for
// the file name first, then the extension.
func Icon(p string) (glyph, color string) {
	base := strings.ToLower(path.Base(p))
	if ic, ok := iconsByName[base]; ok {
		return ic.glyph, ic.color
	}
	if ic, ok := iconsByExt[ext(p)]; ok {
		return ic.glyph, ic.color
	}
	return defaultIcon.glyph, defaultIcon.color
}
