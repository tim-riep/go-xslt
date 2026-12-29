import { useMemo } from "react";
import { useTheme, useWrapLines } from "../state/prefs";
import CodeMirror from "@uiw/react-codemirror";
import { json } from "@codemirror/lang-json";
import { xml } from "@codemirror/lang-xml";
import { linter, lintGutter, type Diagnostic as CMDiagnostic } from "@codemirror/lint";
import { EditorState } from "@codemirror/state";
import { EditorView } from "@codemirror/view";
import { githubDark, githubLight } from "@uiw/codemirror-theme-github";
import type { Diagnostic } from "../lib/api";

interface EditorProps {
  value: string;
  onChange: (value: string) => void;
  /** Engine diagnostics to render in the gutter / inline (already filtered to this document). */
  diagnostics?: Diagnostic[];
  readOnly?: boolean;
  /** Syntax highlighting mode; XML (also used for XSLT/XSD) unless told otherwise. */
  language?: "xml" | "json";
}

/** Convert a 1-based (line, col) to a 0-based document offset. */
function offsetOf(doc: { line: (n: number) => { from: number; length: number }; lines: number }, line: number, col: number): number {
  const ln = Math.min(Math.max(line, 1), doc.lines);
  const lineObj = doc.line(ln);
  const c = Math.max(col, 1) - 1;
  return lineObj.from + Math.min(c, lineObj.length);
}

// No blinking caret in a viewer: the text is selectable and copyable, not editable.
const hideCaret = EditorView.theme({ ".cm-cursor, .cm-dropCursor": { display: "none" } });

/** ReadOnlyViewer renders text (formatted output) in a read-only, syntax-
 * highlighted CodeMirror with no editing affordances. It uses the read-only
 * *state*, not `editable: false`: a non-editable CodeMirror cannot take focus,
 * so Ctrl/Cmd+A (select all), Ctrl/Cmd+C and keyboard selection never reached
 * it. This one is focusable and selectable, it just refuses edits. */
export function ReadOnlyViewer({ value, language = "xml" }: { value: string; language?: "xml" | "json" }) {
  const wrap = useWrapLines();
  const cmTheme = useTheme() === "light" ? githubLight : githubDark;
  return (
    <CodeMirror
      value={value}
      theme={cmTheme}
      height="100%"
      style={{ height: "100%", fontSize: 13 }}
      extensions={[language === "json" ? json() : xml(), ...(wrap ? [EditorView.lineWrapping] : []), EditorState.readOnly.of(true), hideCaret]}
      basicSetup={{
        lineNumbers: true,
        foldGutter: true,
        highlightActiveLine: false,
        highlightActiveLineGutter: false,
      }}
    />
  );
}

/** XSLT is XML, so the XML language mode + a diagnostics linter cover it;
 * `.json` files get the JSON mode (`language="json"`). */
export function Editor({ value, onChange, diagnostics = [], readOnly = false, language = "xml" }: EditorProps) {
  const wrap = useWrapLines();
  const cmTheme = useTheme() === "light" ? githubLight : githubDark;
  const lintExt = useMemo(
    () =>
      linter((view): CMDiagnostic[] => {
        const doc = view.state.doc;
        return diagnostics
          .filter((d) => d.line > 0 && !d.document)
          .map((d) => {
            const from = offsetOf(doc as any, d.line, d.col || 1);
            // Highlight to end of the line when no precise column span is known.
            const lineObj = (doc as any).line(Math.min(Math.max(d.line, 1), (doc as any).lines));
            const to = d.col > 0 ? Math.min(from + 1, lineObj.from + lineObj.length) : lineObj.from + lineObj.length;
            return {
              from,
              to: Math.max(to, from),
              severity: d.severity === "error" ? "error" : "warning",
              message: d.code ? `[${d.code}] ${d.message}` : d.message,
            } as CMDiagnostic;
          });
      }),
    [diagnostics],
  );

  return (
    <CodeMirror
      value={value}
      theme={cmTheme}
      height="100%"
      style={{ height: "100%", fontSize: 13 }}
      extensions={[language === "json" ? json() : xml(), lintGutter(), lintExt, ...(wrap ? [EditorView.lineWrapping] : [])]}
      onChange={onChange}
      readOnly={readOnly}
      basicSetup={{ lineNumbers: true, foldGutter: true, highlightActiveLine: !readOnly }}
    />
  );
}
