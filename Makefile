dev:
	git ls-files -co --exclude-standard | entr -c -r go run . -allow-uploads=5978a702b8539a64

statics: static/htmx.min.js static/three-dots.svg

static/htmx.min.js:
	curl -o $@ https://unpkg.com/htmx.org@2.0.2/dist/htmx.min.js

static/three-dots.svg:
	curl -o $@ http://samherbert.net/svg-loaders/svg-loaders/three-dots.svg
