package handler

import (
	"bytes"
	"context"
	"fmt"
	"html"
	"html/template"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/heyLu/lp/go/things/storage"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

var All = Handlers([]Handler{
	// TODO: bookmark <url> note
	ReminderHandler{},
	BlobHandler{},
	CanvasHandler{},
	TrackHandler{},
	NoteHandler{},
	LaterHandler{},
	TaskHandler{},
	ByDateHandler{},
	JavaScriptHandler{},
	SettingHandler{},
	MathHandler{},
	HelpHandler{},
	OverviewHandler{},
	SearchHandler{},
})

type Handlers []Handler

func (hs Handlers) For(kind string) (string, Handler) {
	for _, h := range hs {
		k, _ := h.CanHandle("")
		if k == kind {
			return kind, h
		}
	}

	// try if someone can handle it, e.g. if kind is 2024-08
	for _, h := range hs {
		_, ok := h.CanHandle(kind)
		if ok {
			return kind, h
		}
	}

	return "", nil
}

type Handler interface {
	CanHandle(input string) (string, bool)
	Parse(input string) (Thing, error)

	Query(ctx context.Context, db storage.Storage, namespace string, input string) (storage.Rows, error)
	Render(ctx context.Context, row *storage.Row) (Renderer, error)
}

type Thing interface {
	ToRow() *storage.Row
}

type Renderer interface {
	Render(ctx context.Context, w http.ResponseWriter) error
}

type StringRenderer string

func (sr StringRenderer) Render(ctx context.Context, w http.ResponseWriter) error {
	fmt.Fprintln(w, "<pre>"+html.EscapeString(string(sr))+"</pre")
	return nil
}

type HTMLRenderer string

func (hr HTMLRenderer) Render(ctx context.Context, w http.ResponseWriter) error {
	fmt.Fprintln(w, hr)
	return nil
}

type ListRenderer []Renderer

func (lr ListRenderer) Render(ctx context.Context, w http.ResponseWriter) error {
	fmt.Fprintln(w, "<ul>")
	for _, r := range lr {
		fmt.Fprintln(w, "<li>")
		err := r.Render(ctx, w)
		if err != nil {
			return err
		}
		fmt.Fprintln(w, "</li>")
	}
	fmt.Fprintln(w, "</ul>")
	return nil
}

type SequenceRenderer []Renderer

func (sr SequenceRenderer) Render(ctx context.Context, w http.ResponseWriter) error {
	for _, r := range sr {
		err := r.Render(ctx, w)
		if err != nil {
			return err
		}
	}
	return nil
}

type TemplateRenderer struct {
	*template.Template

	Metadata *storage.Metadata
	Data     any
}

func (tr TemplateRenderer) Render(ctx context.Context, w http.ResponseWriter) error {
	return tr.Template.ExecuteTemplate(w, "thing", tr.Data)
}

var commonMarkdown = goldmark.New(goldmark.WithExtensions(extension.GFM))

var commonFuncs = template.FuncMap{
	// TODO: linkify tags
	"markdown": func(md string) (template.HTML, error) {
		buf := new(bytes.Buffer)
		err := commonMarkdown.Convert([]byte(md), buf)
		if err != nil {
			return "", err
		}
		return template.HTML(buf.String()), nil
	},
	"lines": func(s string) int {
		return strings.Count(s, "\n")
	},
	"add": func(a, b int) int {
		return a + b
	},
	"shorten": func(s string, maxLength int) string {
		if len(s) <= maxLength {
			return s
		}
		return s[0:maxLength] + "…"
	},
	"pathescape": func(s string) string {
		return url.PathEscape(strings.ReplaceAll(s, " ", "-"))
	},
	"extension": func(p string) string {
		ext := path.Ext(p)
		if len(ext) > 0 {
			ext = ext[1:]
		}
		ext = strings.ToLower(ext)
		return ext
	},
}

var commonTemplates = template.Must(template.New("").Funcs(commonFuncs).Parse(`
{{ define "thing" }}
{{ $url := print "/" .Namespace "/" .Kind "/" .ID }}
{{ if (ne .Summary "") }}{{ $url = print $url "/" (shorten .Summary 30 | pathescape) }}{{ end }}
<section class="thing {{ .Kind }}" data-id="{{ .ID }}" data-url="{{ $url }}">
	<div class="content">
	{{ template "content" . }}
	</div>

	<footer class="meta">
		<div class="kind"><em>{{ .Kind }}</em></div>

		<a href="{{ $url }}"><time class="date-created" time="{{ .DateCreated }}" title="{{ .DateCreated }}">{{ .DateCreated.Format "2006-01-02 15:04:05" }}</time></a>
		{{ if (gt .DateModified.Unix 0) }}
			<time class="date-modified" time="{{ .DateModified }}" title="{{ .DateModified}}">{{ .DateModified.Format "2006-01-02 15:04:05" }}</time>
		{{ end }}

		<div class="tags">{{ range .Tags }}{{ if (gt (len .) 1) }}<a href="/tag/{{ slice . 1 }}">{{ . }}</a> {{ end }}{{ end }}</div>

		{{ if .Ref.Valid }}<div class="ref">see also: <a href="{{ .Ref.String }}">{{ .Ref.String }}</a></div>{{ end }}
	</footer>
</section>
{{ end }}
`))
