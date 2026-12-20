package handler

import (
	"context"
	"html/template"
	"strings"

	"github.com/heyLu/lp/go/things/storage"
)

var _ Handler = CanvasHandler{}

type CanvasHandler struct{}

func (nh CanvasHandler) CanHandle(input string) (string, bool) {
	return "canvas", strings.HasPrefix(input, "canvas")
}

func (nh CanvasHandler) Parse(input string) (Thing, error) {
	idx := strings.Index(input, " ")
	if idx == -1 {
		idx = len(input)
	}
	var summary string
	if len(input) > idx+1 {
		summary = input[idx+1:]
	}

	canvas := Canvas{
		Row: &storage.Row{
			Metadata: storage.Metadata{
				Kind: "canvas",
			},
			Summary: summary,
		},
	}

	return canvas, nil
}

func (nh CanvasHandler) Query(ctx context.Context, db storage.Storage, namespace string, input string) (storage.Rows, error) {
	parts := strings.SplitN(input, " ", 2)
	if len(parts) == 1 {
		return db.Query(ctx, namespace, storage.Kind("canvas"))
	}
	return db.Query(ctx, namespace, storage.Kind("canvas"), storage.Match("summary", parts[1]))
}

func (nh CanvasHandler) Render(ctx context.Context, row *storage.Row) (Renderer, error) {
	return TemplateRenderer{
		Template: canvasTemplate,
		Data:     Canvas{Row: row},
	}, nil
}

type Canvas struct {
	*storage.Row
}

func (n Canvas) ToRow() *storage.Row { return n.Row }

var canvasTemplate = template.Must(template.Must(commonTemplates.Clone()).Parse(`
{{ define "content" }}
<header>
	{{ if .Content.Valid }}<h1>{{ end }}
	{{ markdown .Summary }}
	{{ if .Content.Valid }}</h1>{{ end }}
</header>

{{ markdown .Content.String }}

	<div style="position: fixed; right: 0;">
	  <span id="controls" style="position: absolute; top: 0; right: 0;"></span>
	  <canvas id="canvas" style="touch-action: none; background: #fff;"></canvas>
	</div>

<script src="/static/canvas.js"></script>
<script>
	let canvas = new Canvas(document.getElementById("canvas"), document.getElementById("controls"), window);
	canvas.draw();
</script>
{{ end }} 
`))
