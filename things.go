package main

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"html/template"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"log"
	mathrand "math/rand"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"golang.org/x/image/draw"

	"github.com/heyLu/lp/go/things/handler"
	"github.com/heyLu/lp/go/things/storage"
)

var settings struct {
	Addr   string
	DBPath string

	AllowUploads string
	UploadPath   string
}

//go:embed static
var staticFS embed.FS

func main() {
	flag.StringVar(&settings.Addr, "addr", "localhost:5000", "Address to listen on")
	flag.StringVar(&settings.DBPath, "db-path", "things.db", "Path to db file")
	flag.StringVar(&settings.AllowUploads, "allow-uploads", "", "Namespaces that are allowed to upload files")
	flag.StringVar(&settings.UploadPath, "upload-path", "", "Path to store uploaded files at (defaults to ./uploads next to the database)")
	flag.Parse()

	if settings.UploadPath == "" {
		uploadPath, err := filepath.Abs(filepath.Join(filepath.Dir(settings.DBPath), "uploads"))
		if err != nil {
			log.Fatal(err)
		}

		settings.UploadPath = uploadPath
	}

	dbStorage, err := storage.NewDBStorage(context.Background(), "file:"+settings.DBPath)
	if err != nil {
		log.Fatal(err)
	}
	defer dbStorage.Close()

	things := &Things{
		handlers: handler.All,
		storage:  dbStorage,
	}

	things.kinds = make(map[string]bool, len(things.handlers))
	for _, h := range things.handlers {
		kind, _ := h.CanHandle("")
		if kind == "" {
			log.Fatalf("invalid handler %#v", h)
		}
		things.kinds[kind] = true
	}

	router := chi.NewRouter()

	namespaceMiddleware := NamespaceMiddleware{router: router, kinds: things.kinds}
	tokenMiddleware := tokenMiddleware{dbStorage}
	router.Use(
		middleware.Logger,
		middleware.Recoverer,
		namespaceMiddleware.Middleware,
		tokenMiddleware.Middleware,
	)

	router.Get("/", things.HandleList)

	router.Get("/token", tokenMiddleware.HandleToken)
	router.Post("/token", tokenMiddleware.SetToken)

	router.Post("/namespace", things.HandleSetNamespace)

	router.Route("/{namespace}", func(namespaceRouter chi.Router) {
		namespaceRouter.Use(namespaceMiddleware.Middleware)

		namespaceRouter.Get("/thing", things.HandleThing)
		namespaceRouter.Post("/thing", things.HandleThing)

		namespaceRouter.Get("/{kind}", things.HandleList)
		namespaceRouter.Post("/{kind}", things.HandleCreate)

		namespaceRouter.Get("/{kind}/{id}", things.HandleFind)
		namespaceRouter.Get("/{kind}/{id}/{slug}", things.HandleFind)
		namespaceRouter.Get("/{kind}/{id}/raw", things.HandleFindRaw)
		namespaceRouter.Get("/{kind}/{id}/{slug}/raw", things.HandleFindRaw)
		namespaceRouter.Post("/{kind}/{id}", things.HandleEdit)
		namespaceRouter.Post("/{kind}/{id}/{slug}", things.HandleEdit)
	})

	router.Get("/{kind}", func(w http.ResponseWriter, req *http.Request) {
		// check if {kind} param is a valid kind, render a namespace index if not, e.g. to serve /fun-stuff as fun-stuff namespace
		kind := chi.URLParam(req, "kind")
		if _, ok := things.kinds[kind]; kind != "" && !ok {
			things.HandleList(w, req.WithContext(context.WithValue(req.Context(), NamespaceKey, kind)))
			return
		}

		things.HandleList(w, req)
	})

	router.Handle("/static/*", http.FileServerFS(staticFS))

	log.Printf("Listening on http://%s", settings.Addr)
	log.Fatal(http.ListenAndServe(settings.Addr, router))
}

type Things struct {
	handlers handler.Handlers
	kinds    map[string]bool

	storage storage.Storage
}

type Handler func(ctx context.Context, storage storage.Storage, namespace string, w http.ResponseWriter, input string, save bool) error

var ErrNotHandled = errors.New("not handled")

func pageWithContent(w http.ResponseWriter, req *http.Request, input string, content handler.Renderer) {
	namespace := req.Context().Value(NamespaceKey).(string)
	namespaceCookie, err := req.Cookie(NamespaceCookieName)
	if err != nil && err != http.ErrNoCookie {
		fmt.Fprintln(w, err)
		return
	}
	defaultNamespace := ""
	if namespaceCookie != nil {
		defaultNamespace = namespaceCookie.Value
	}

	setNamespaceHTML := ""
	if namespace != defaultNamespace {
		setNamespaceHTML = fmt.Sprintf(` <a href="/namespace" hx-post="/namespace" hx-vals=%q>(set as default)</a>`, html.EscapeString(fmt.Sprintf(`{"namespace": %q}`, namespace)))
	}

	slogans := []string{
		"store things",
		"collect things",
		"remember things",
		"do things",
		"make things",
		"<thing> ...",
	}
	slogan := slogans[mathrand.Intn(len(slogans))]
	fmt.Fprintf(w, `<!doctype html>
<html>
<head>
	<meta charset="utf-8" />
	<meta name="viewport" content="width=device-width,minimum-scale=1,initial-scale=1" />
	<title>things</title>

	<link rel="stylesheet" href="/static/things.css" />
	<link rel="icon" href="data:image/svg+xml,<svg xmlns=%%22http://www.w3.org/2000/svg%%22 viewBox=%%220 0 100 100%%22><text y=%%22.9em%%22 font-size=%%2290%%22>🐦‍⬛</text></svg>" />
</head>

<body>
	<main>
		<form hx-post="/%s/thing" hx-target="#answer" hx-indicator="#waiting">
			<input id="tell-me" name="tell-me" type="text" autofocus autocomplete="off" placeholder="%s"
				value=%q
				hx-get="/%s/thing"
				hx-trigger="input changed delay:250ms"
				hx-target="#answer"
				hx-indicator="#waiting" />
			<input name="save" value="yes" hidden />
			<input type="submit" value="💾" />
		    <img id="waiting" class="htmx-indicator" src="/static/three-dots.svg" />
	    </form>

		<section id="answer">`,
		url.PathEscape(namespace),
		template.HTMLEscapeString(slogan),
		input,
		url.PathEscape(namespace),
	)

	if content != nil {
		err := content.Render(req.Context(), w)
		if err != nil {
			log.Printf("failed to render: %s", err)
		}
	}

	fmt.Fprintf(w, `
		</section>

	</main>

	<footer class="info">
		<span id="namespace">namespace: <a href=%q>%s</a>%s</span>
	</footer>

	<script src="/static/htmx.min.js"></script>
	<script src="/static/things.js"></script>
</body>
</html>`,
		html.EscapeString(namespace),
		html.EscapeString(namespace),
		setNamespaceHTML,
	)
}

func (t *Things) HandleSetNamespace(w http.ResponseWriter, req *http.Request) {
	err := req.ParseForm()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	namespace := req.FormValue("namespace")
	if namespace == "" {
		http.Error(w, "invalid namespace", http.StatusBadRequest)
		return
	}

	namespaceCookie := &http.Cookie{
		Name:  NamespaceCookieName,
		Value: namespace,
	}

	// set cookie again to refresh it
	namespaceCookie.Path = "/"
	namespaceCookie.MaxAge = 60 * 60 * 24 * 365
	namespaceCookie.SameSite = http.SameSiteStrictMode
	http.SetCookie(w, namespaceCookie)

	w.Header().Set("HX-Redirect", "/")
}

func (t *Things) HandleThing(w http.ResponseWriter, req *http.Request) {
	err := req.ParseForm()
	if err != nil {
		http.Error(w, "could not parse form", http.StatusBadRequest)
		return
	}

	tellMe := req.Form.Get("tell-me")

	ctx, cancel := context.WithTimeout(req.Context(), 1*time.Second)
	defer cancel()

	save := req.Method == http.MethodPost

	handled := false
	for _, handler := range t.handlers {
		err := t.handle(ctx, handler, t.storage, w, tellMe, save)
		if err == ErrNotHandled {
			continue
		}

		handled = true

		if err != nil {
			fmt.Fprintln(w, html.EscapeString(err.Error()))
		}

		break
	}

	if !handled {
		fmt.Fprintln(w, "don't know what to do with that (yet)")
	}
}

func (t *Things) handle(ctx context.Context, hndl handler.Handler, storage storage.Storage, w http.ResponseWriter, input string, save bool) error {
	kind, ok := hndl.CanHandle(input)
	if !ok {
		return ErrNotHandled
	}

	fmt.Fprintln(w, kind)

	thing, err := hndl.Parse(input)
	if err != nil {
		return err
	}

	row := thing.ToRow()
	row.Namespace = ctx.Value(NamespaceKey).(string)

	if save {
		err := storage.Insert(ctx, row)
		if err != nil {
			return err
		}

		fmt.Fprintln(w, "saved!")
	}

	seq := []handler.Renderer{}

	if row.Summary != "" {
		// TODO: thing.CanSave and only then preview?
		previewRenderer, err := hndl.Render(ctx, row)
		if err != nil {
			return err
		}

		seq = append(seq,
			previewRenderer,
			handler.HTMLRenderer("<hr />"),
		)
	}

	listRenderer, err := t.renderList(ctx, hndl, row.Namespace, input)
	if err != nil {
		return err
	}
	seq = append(seq, listRenderer)

	renderer := handler.SequenceRenderer(seq)
	return renderer.Render(ctx, w)
}

func (t *Things) HandleList(w http.ResponseWriter, req *http.Request) {
	namespace := req.Context().Value(NamespaceKey).(string)
	kindParam := chi.URLParam(req, "kind")

	if kindParam == namespace {
		kindParam = ""
	}

	kind, hndl := t.handlers.For(kindParam)
	if hndl == nil {
		http.Error(w, "unknown kind "+kindParam, http.StatusNotFound)
		return
	}

	input := kind
	renderer, err := t.renderList(req.Context(), hndl, namespace, input)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	pageWithContent(w, req, input, renderer)
}

func (t *Things) renderList(ctx context.Context, hndl handler.Handler, namespace string, input string) (handler.Renderer, error) {
	rows, err := hndl.Query(ctx, t.storage, namespace, input)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var prevDate *time.Time

	res := []handler.Renderer{}
	for rows.Next() {
		var row storage.Row
		err := rows.Scan(&row)
		if err != nil {
			return nil, err
		}

		seq := make([]handler.Renderer, 0, 2)
		if prevDate == nil || prevDate.Format(time.DateOnly) != row.DateCreated.Format(time.DateOnly) {
			seq = append(seq, handler.HTMLRenderer(fmt.Sprintf(`<span class="timeline">%s</span>`, row.DateCreated.Format(time.DateOnly))))
			prevDate = &row.DateCreated
		}

		renderer, err := hndl.Render(ctx, &row)
		if err != nil {
			return nil, err
		}
		seq = append(seq, renderer)

		res = append(res, handler.SequenceRenderer(seq))
	}

	return handler.ListRenderer(res), nil
}

func (t *Things) HandleCreate(w http.ResponseWriter, req *http.Request) {
	namespace := chi.URLParam(req, "namespace")

	if !strings.Contains(settings.AllowUploads, namespace) {
		log.Printf("uploads not allowed for %q", namespace)
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}

	contentType, _, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	finishFn := func(row *storage.Row) error { return nil }

	var row storage.Row
	switch contentType {
	case "application/json":
		dec := json.NewDecoder(req.Body)
		err := dec.Decode(&row)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	case "multipart/form-data":
		r, err := req.MultipartReader()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		var fileName string
		fileHeaders := map[string]string{}

		part, err := r.NextPart()
		for err != io.EOF {
			switch part.FormName() {
			case "file":
				uploadDir := filepath.Join(settings.UploadPath, namespace)
				err := os.MkdirAll(uploadDir, 0755)
				if err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}

				f, err := os.CreateTemp(uploadDir, "things-upload-*")
				if err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				defer f.Close()

				n, err := io.Copy(f, part)
				if err != nil {
					cleanupErr := os.Remove(f.Name())
					if cleanupErr != nil {
						log.Printf("cleanup remove failed: %s", cleanupErr)
					}

					err = fmt.Errorf("upload write: %w", err)
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}

				for k, v := range part.Header {
					if k == "Content-Disposition" {
						continue
					}

					fileHeaders[strings.ToLower(k)] = strings.Join(v, ", ")
				}

				fileName = part.FileName()

				finishFn = func(row *storage.Row) error {
					uploadPath := filepath.Join(uploadDir, UploadFileName(row))
					err := os.Rename(f.Name(), uploadPath)
					if err != nil {
						return err
					}

					if needsThumbnail(fileName, n) {
						go func() {
							err := createThumbnail(uploadPath)
							if err != nil {
								log.Printf("creating thumbnail for %q: %s", uploadPath, err)
							}
						}()
					}

					return nil
				}
			case "thing":
				dec := json.NewDecoder(part)
				err = dec.Decode(&row)
				if err != nil {
					err = fmt.Errorf("thing json decode: %w", err)
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
			default:
				http.Error(w, fmt.Sprintf("unknown part %q", part.FormName()), http.StatusBadRequest)
				return
			}

			part, err = r.NextPart()
		}

		if row.Summary == "" {
			row.Summary = fileName
		} else {
			if row.Fields == nil {
				row.Fields = map[string]any{}
			}
			row.Fields["file-name"] = fileName
		}

		row.NoGuessTags = true // content is binary, no guessing!

		if row.Fields == nil && len(fileHeaders) > 0 {
			row.Fields = map[string]any{}
		}
		for k, v := range fileHeaders {
			row.Fields[k] = v
		}
	default:
		http.Error(w, fmt.Sprintf("unsupported content-type: %q", req.Header.Get("Content-Type")), http.StatusBadRequest)
		return
	}

	row.Metadata.Namespace = namespace
	row.Metadata.Kind = chi.URLParam(req, "kind")

	row.DateCreated = time.Now()

	err = t.storage.Insert(req.Context(), &row)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	err = finishFn(&row)
	if err != nil {
		cleanupErr := t.storage.Delete(req.Context(), row.Namespace, row.ID)
		if cleanupErr != nil {
			log.Printf("cleanup delete failed: %s", cleanupErr)
		}

		err = fmt.Errorf("finish failed: %w", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	resp := struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
	}{
		ID:     row.ID,
		Status: "ok",
	}
	enc := json.NewEncoder(w)
	err = enc.Encode(resp)
	if err != nil {
		log.Printf("could not write response: %s", err)
	}
}

func needsThumbnail(filePath string, fileSize int64) bool {
	if fileSize < 1*1024*1024 {
		return false
	}

	ext := filepath.Ext(strings.ToLower(filePath))
	switch ext {
	case ".png", ".jpg", ".jpeg":
		return true
	default:
		return false
	}
}

func ToThumbnailPath(filePath string) string {
	dir, file := filepath.Split(filePath)
	ext := filepath.Ext(file)
	return filepath.Join(dir, file[:len(file)-len(ext)]+"-thumb.png")
}

func createThumbnail(filePath string) error {
	f, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	defer f.Close()

	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return fmt.Errorf("decode config: %w", err)
	}

	if cfg.Width > 6500 || cfg.Height > 6500 {
		return fmt.Errorf("image too big")
	}

	// seek back to start for full decode?
	_, err = f.Seek(0, 0)
	if err != nil {
		return fmt.Errorf("seek: %w", err)
	}

	img, _, err := image.Decode(f)
	if err != nil {
		return fmt.Errorf("decode: %w", err)
	}

	thumb := image.NewRGBA(image.Rect(0, 0, cfg.Width/5, cfg.Height/5))
	draw.ApproxBiLinear.Scale(thumb, thumb.Bounds(), img, img.Bounds(), draw.Over, nil)

	tf, err := os.OpenFile(ToThumbnailPath(filePath), os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0644)
	if err != nil {
		return fmt.Errorf("create thumb: %w", err)
	}
	defer tf.Close()
	defer func() {
		if err != nil {
			_ = os.Remove(tf.Name())
		}
	}()

	err = png.Encode(tf, thumb)
	if err != nil {
		return fmt.Errorf("write thumb: %w", err)
	}

	return nil
}

func UploadFileName(row *storage.Row) string {
	return url.PathEscape(fmt.Sprintf("%d-%s-%s", row.ID, row.Kind, row.Summary))
}

func (t *Things) HandleEdit(w http.ResponseWriter, req *http.Request) {
	if req.Header.Get("Content-Type") == "application/json" {
		t.handleEditJSON(w, req)
		return
	}

	err := req.ParseForm()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	id, err := strconv.ParseInt(chi.URLParam(req, "id"), 10, 64)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	row := storage.Row{
		Metadata: storage.Metadata{
			Namespace: chi.URLParam(req, "namespace"),
			Kind:      chi.URLParam(req, "kind"),
			ID:        id,
		},

		Summary: req.FormValue("summary"),
	}

	if req.FormValue("content") != "" {
		row.Content.Valid = true
		row.Content.String = req.FormValue("content")
	}

	if req.FormValue("bool-valid") == "true" {
		row.Bool.Valid = true
		row.Bool.Bool = req.FormValue("bool") == "on"
	}

	err = t.storage.Update(req.Context(), &row)
	if err != nil {
		log.Println(err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Location", req.URL.Path)
	w.WriteHeader(http.StatusSeeOther)
}

func (t *Things) handleEditJSON(w http.ResponseWriter, req *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(req, "id"), 10, 64)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	row := storage.Row{
		Metadata: storage.Metadata{
			Namespace: chi.URLParam(req, "namespace"),
			Kind:      chi.URLParam(req, "kind"),
			ID:        id,
		},
	}

	var data storage.Row
	dec := json.NewDecoder(req.Body)

	err = dec.Decode(&data)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	row.Fields = data.Fields

	err = t.storage.Update(req.Context(), &row)
	if err != nil {
		log.Println(err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Location", req.URL.Path)
	w.WriteHeader(http.StatusSeeOther)
}

func (t *Things) HandleFind(w http.ResponseWriter, req *http.Request) {
	row, err := t.storage.Find(req.Context(), chi.URLParam(req, "namespace"), chi.URLParam(req, "id"))
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}

		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if req.Header.Get("Accept") == "application/json" {
		w.Header().Add("Content-Type", "application/json")

		enc := json.NewEncoder(w)
		err = enc.Encode(row)
		if err != nil {
			log.Printf("failed to render json: %s", err)
		}

		return
	}

	var kindRenderer handler.Renderer
	kind, hndl := t.handlers.For(row.Kind)
	if hndl != nil {
		kindRenderer, err = hndl.Render(req.Context(), row)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if kind == "" {
		kindRenderer = handler.StringRenderer(fmt.Sprintf("no renderer for %q", row.Kind))
	}

	editRenderer, err := (&handler.GenericHandler{}).Render(req.Context(), row)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	renderer := handler.SequenceRenderer([]handler.Renderer{
		editRenderer,
		handler.HTMLRenderer("<em>preview:</em>"),
		kindRenderer,
	})

	pageWithContent(w, req, "", renderer)
}

func (t *Things) HandleFindRaw(w http.ResponseWriter, req *http.Request) {
	row, err := t.storage.Find(req.Context(), chi.URLParam(req, "namespace"), chi.URLParam(req, "id"))
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}

		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	filePath := filepath.Join(settings.UploadPath, row.Namespace, UploadFileName(row))
	stat, err := os.Stat(filePath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}

		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if req.URL.Query().Has("thumb") {
		if !needsThumbnail(filePath, stat.Size()) {
			http.Redirect(w, req, req.URL.Path, http.StatusSeeOther)
			return
		}

		thumbnailPath := ToThumbnailPath(filePath)

		_, err := os.Stat(thumbnailPath)
		if err != nil && errors.Is(err, fs.ErrNotExist) {
			done := false
			go func() {
				err := createThumbnail(filePath)
				if err != nil {
					log.Printf("create thumbnail: %s", err)
					return
				}
				done = true
			}()
			time.Sleep(100 * time.Millisecond)
			if done {
				filePath = thumbnailPath
			}
		} else {
			filePath = thumbnailPath
		}
	}

	f, err := os.Open(filePath)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer f.Close()

	_, _ = io.Copy(w, f)
}

var NamespaceKey struct{}
var NamespaceCookieName = "things_namespace"

type NamespaceMiddleware struct {
	router chi.Router
	kinds  map[string]bool
}

func (nm *NamespaceMiddleware) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/token" || strings.HasPrefix(req.URL.Path, "/static/") {
			next.ServeHTTP(w, req)
			return
		}

		routeCtx := chi.NewRouteContext()
		nm.router.Match(routeCtx, req.Method, req.URL.Path)

		namespace := routeCtx.URLParam("namespace")
		if _, ok := nm.kinds[routeCtx.URLParam("kind")]; namespace == "" && !ok {
			namespace = routeCtx.URLParam("kind")
		}
		if namespace != "" {
			ctx := context.WithValue(req.Context(), NamespaceKey, namespace)
			next.ServeHTTP(w, req.WithContext(ctx))
			return
		}

		namespaceCookie, err := req.Cookie(NamespaceCookieName)
		if err != nil && err != http.ErrNoCookie {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		if err == http.ErrNoCookie {
			// http.Redirect(w, req, "/new-namespace", http.StatusSeeOther)
			// return

			// TODO: only set on first save? 🤔

			ns := make([]byte, 8)
			_, err := rand.Read(ns)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}

			namespaceCookie = &http.Cookie{
				Name:  NamespaceCookieName,
				Value: fmt.Sprintf("%x", ns),
			}
		}

		// set cookie again to refresh it
		namespaceCookie.Path = "/"
		namespaceCookie.MaxAge = 60 * 60 * 24 * 365
		namespaceCookie.SameSite = http.SameSiteStrictMode
		http.SetCookie(w, namespaceCookie)

		namespace = namespaceCookie.Value

		ctx := context.WithValue(req.Context(), NamespaceKey, namespace)
		next.ServeHTTP(w, req.WithContext(ctx))
	})
}

type tokenMiddleware struct {
	storage.Storage
}

var TokenCookieName = "things_namespace_token"

func (s tokenMiddleware) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/token" || strings.HasPrefix(req.URL.Path, "/static/") {
			next.ServeHTTP(w, req)
			return
		}

		namespace := req.Context().Value(NamespaceKey).(string)
		tokens, err := s.getTokens(req.Context(), namespace)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		if len(tokens) == 0 {
			next.ServeHTTP(w, req)
			return
		}

		tokenCookie, err := req.Cookie(TokenCookieName)
		if err != nil && err != http.ErrNoCookie {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		if err == http.ErrNoCookie || !slices.Contains(tokens, tokenCookie.Value) {
			http.Redirect(w, req, "/token?redirect-to="+url.QueryEscape(req.URL.Path), http.StatusSeeOther)
			return
		}

		// set cookie again to refresh it
		tokenCookie.Path = "/"
		tokenCookie.MaxAge = 60 * 60 * 24 * 365
		tokenCookie.SameSite = http.SameSiteStrictMode
		http.SetCookie(w, tokenCookie)

		next.ServeHTTP(w, req)
	})
}

func (s tokenMiddleware) getTokens(ctx context.Context, namespace string) ([]string, error) {
	rows, err := s.Query(ctx, namespace, storage.Kind("setting"), storage.Summary("namespace.token"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	tokens := make([]string, 0, 1)
	for rows.Next() {
		var row storage.Row
		err := rows.Scan(&row)
		if err != nil {
			return nil, err
		}

		if !row.Content.Valid {
			return nil, fmt.Errorf("no value for namespace.token")
		}
		tokens = append(tokens, row.Content.String)
	}

	return tokens, nil
}

func (s tokenMiddleware) HandleToken(w http.ResponseWriter, req *http.Request) {
	fmt.Fprintf(w, `
<!doctype html>
<html>
<head>
	<meta charset="utf-8" />
	<meta name="viewport" content="width=device-width,minimum-scale=1,initial-scale=1" />
	<title>things</title>

	<link rel="stylesheet" href="/static/things.css" />
	<link rel="icon" href="data:image/svg+xml,<svg xmlns=%%22http://www.w3.org/2000/svg%%22 viewBox=%%220 0 100 100%%22><text y=%%22.9em%%22 font-size=%%2290%%22>🐦‍⬛</text></svg>" />
</head>

<body>
	<main>
		<form target="/token?redirect-to=%s" method="POST">
			<input name="token" type="text" size="50" placeholder="token" />
			<input type="submit" value="Set token" />
		</form>

		<hr />

		<form target="/token?redirect-to=%s" method="POST">
			<input type="hidden" name="delete" value="delete" />
			<input type="submit" value="Delete token" />
		</form>
	</main>
</body>
</html>`,
		html.EscapeString(req.URL.Query().Get("redirect-to")),
		html.EscapeString(req.URL.Query().Get("redirect-to")),
	)
}

func (s tokenMiddleware) SetToken(w http.ResponseWriter, req *http.Request) {
	err := req.ParseForm()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	token := req.FormValue("token")
	cookie := &http.Cookie{
		Name:     TokenCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   60 * 60 * 24 * 365,
		SameSite: http.SameSiteStrictMode,
	}

	if req.FormValue("delete") == "delete" {
		cookie.Value = ""
		cookie.MaxAge = -1
	}

	http.SetCookie(w, cookie)

	redirectTo := req.URL.Query().Get("redirect-to")
	if redirectTo == "" {
		redirectTo = "/"
	}
	http.Redirect(w, req, redirectTo, http.StatusSeeOther)
}
