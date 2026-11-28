# ADR 0002 · Embed the server dashboard

Use templ for markup, local HTMX for fragment refresh and the Tailwind CLI for CSS. Compile templates and embed version-locked distribution files in the Go executable. Check in generated files and license notices so a plain Go build can use them directly. The CI drift check regenerates them from source. The browser can load the full page without JavaScript, and a same-origin content security policy allows the local assets and fragment request.

This keeps the dashboard and its server adapters on a single listener and removes any runtime Node or CDN dependency.
