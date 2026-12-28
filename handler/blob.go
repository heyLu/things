package handler

import (
	"context"
	"html/template"
	"strings"

	"github.com/heyLu/lp/go/things/storage"
)

var _ Handler = BlobHandler{}

type BlobHandler struct{}

func (nh BlobHandler) CanHandle(input string) (string, bool) {
	return "blob", strings.HasPrefix(input, "blob")
}

func (nh BlobHandler) Parse(input string) (Thing, error) {
	idx := strings.Index(input, " ")
	if idx == -1 {
		idx = len(input)
	}
	var summary string
	if len(input) > idx+1 {
		summary = input[idx+1:]
	}

	blob := Blob{
		Row: &storage.Row{
			Metadata: storage.Metadata{
				Kind: "blob",
			},
			Summary: summary,
		},
	}

	return blob, nil
}

func (nh BlobHandler) Query(ctx context.Context, db storage.Storage, namespace string, input string) (storage.Rows, error) {
	parts := strings.SplitN(input, " ", 2)
	if len(parts) == 1 {
		return db.Query(ctx, namespace, storage.Kind("blob"))
	}
	return db.Query(ctx, namespace, storage.Kind("blob"), storage.Match("summary", parts[1]))
}

func (nh BlobHandler) Render(ctx context.Context, row *storage.Row) (Renderer, error) {
	return TemplateRenderer{
		Template: blobTemplate,
		Data:     Blob{Row: row},
	}, nil
}

type Blob struct {
	*storage.Row
}

func (n Blob) ToRow() *storage.Row { return n.Row }

var blobTemplate = template.Must(template.Must(commonTemplates.Clone()).Parse(`
{{ define "content" }}
<header>
	{{ .Summary }}
</header>

{{ $url := print "/" .Namespace "/" .Kind "/" .ID "/raw" }}
{{ if (eq (extension .Summary) "png" "jpg" "jpeg" "gif" "svg" "webp") }}
<img src="{{ $url }}" srcset="{{ $url }}?thumb 600w, {{ $url }} 1000px" sizes="(width < 600px) 600px, 1000px" />
{{ else if (eq (extension .Summary) "mp3" "wav" "ogg" "flac") }}
<audio controls src="{{ $url }}"></audio>
{{ else }}
<details>
{{ .Content.String }}
</details>
{{ end }}

{{ end }} 
`))
