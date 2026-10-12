package ui

// Readable is an answer's markdown with ChatGPT's widget tags, citation
// marks and LaTeX turned into plain markdown, for the command line. The
// sources (Backend Sourcer) turn <Cite> tags into "↗ site" links; with none
// the citations vanish.
func Readable(md string, sources map[string]Source) string {
	return prepare(renderWidgets(md, sources, false))
}
