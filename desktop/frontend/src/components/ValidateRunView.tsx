import { useCallback, useEffect, useRef, useState } from "react";
import type { DockviewApi } from "dockview-react";
import { FileKind, runValidate, XSDVersion, type SavedRun, type ValidateResult } from "../lib/api";
import { RUN_SHORTCUT } from "../lib/platform";
import { useT } from "../i18n";
import { runsMessages } from "../i18n/messages/runs";
import { buffers, useBuffer } from "../state/buffers";
import { dirname } from "../state/paths";
import { useLanguage } from "../state/prefs";
import { useProjectActions } from "../state/projectActions";
import { useRunner } from "../state/runner";
import { useAppState } from "../state/store";
import type { RunTab } from "../state/types";
import { DockLayout, setWidths, type DockPane } from "./DockLayout";
import { Editor } from "./Editor";
import { DiagnosticsList } from "./ResultParts";
import { FilePickerField } from "./FilePickerField";
import { SchemaListEditor } from "./SchemaListEditor";

/** The default arrangement: schema | instance | result, side by side. */
function arrangeValidate(api: DockviewApi) {
  api.addPanel({ id: "schema", component: "pane", title: "Schema" });
  api.addPanel({ id: "instance", component: "pane", title: "Instance XML", position: { referencePanel: "schema", direction: "right" } });
  api.addPanel({ id: "validation", component: "pane", title: "Validation", position: { referencePanel: "instance", direction: "right" } });
  setWidths(api, ["schema", "instance", "validation"], [32, 34, 34]);
}

/** A saved "validate" run, against XSD 1.0 or 1.1. Both the schema and the
 * instance default to INLINE text typed straight into the run — no project
 * file required, so you can paste an XSD and an XML instance and validate
 * immediately. Either can be switched to a real project file instead (a
 * multi-file schema set, for xs:import/xs:include/xs:redefine across
 * files — or an instance that's also being edited as a plain tab); the
 * switch is non-destructive in both directions, so going back to inline
 * keeps whatever was last typed there. */
export function ValidateRunView({ tab, run }: { tab: RunTab; run: SavedRun }) {
  const state = useAppState();
  const actions = useProjectActions();
  const project = state.projects[tab.projectId];
  const t = useT(runsMessages);
  const language = useLanguage();

  const schemas = run.schemas ?? [];
  const schemaInline = run.schemaInline ?? "";
  const instancePath = run.instance ?? "";
  const instanceInline = run.instanceInline ?? "";
  const schemaFileMode = schemas.length > 0;
  const instanceFileMode = instancePath !== "";
  // Run.XSDVersion is a plain string in the manifest (so the on-disk JSON
  // doesn't depend on the engine's enum shape); the <select> below only ever
  // writes "1.0"/"1.1", so this narrowing is safe.
  const version = (run.xsdVersion || XSDVersion.XSD10) as XSDVersion;

  useEffect(() => {
    if (instanceFileMode) void buffers.ensureLoaded(tab.projectId, instancePath);
  }, [tab.projectId, instancePath, instanceFileMode]);
  const instanceBuf = useBuffer(tab.projectId, instanceFileMode ? instancePath : null);

  const [autoRun, setAutoRun] = useState(true);

  const execute = useCallback(async () => {
    const schemaTexts = schemaFileMode
      ? await Promise.all(
          schemas.map(async (p) => {
            await buffers.ensureLoaded(tab.projectId, p);
            return buffers.get(tab.projectId, p).text;
          }),
        )
      : [schemaInline];
    const instanceText = instanceFileMode ? instanceBuf.text : instanceInline;
    // A relative schemaLocation starts at the file it is written in; any file of the
    // project may be read.
    const first = schemaFileMode ? schemas[0] : instanceFileMode ? instancePath : "";
    const baseDir = first.includes("/") ? `${tab.projectId}/${dirname(first)}` : tab.projectId;
    return runValidate({ schemas: schemaTexts, instance: instanceText, version, baseDir, language, maxErrors: 0, security: { allowNetwork: false, allowedDirs: [tab.projectId] } });
  }, [schemaFileMode, schemas, schemaInline, instanceFileMode, instancePath, instanceBuf.text, instanceInline, version, tab.projectId, language]);

  const { run: doRun, status, result } = useRunner<ValidateResult>(tab.id, tab.projectId, execute);
  const running = status === "running";
  const hasSchema = schemaFileMode || schemaInline.trim() !== "";

  const debounceRef = useRef<number | undefined>(undefined);
  useEffect(() => {
    if (!autoRun) return;
    window.clearTimeout(debounceRef.current);
    debounceRef.current = window.setTimeout(() => void doRun(), 500);
    return () => window.clearTimeout(debounceRef.current);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [instanceBuf.text, instanceInline, JSON.stringify(schemas), schemaInline, version, autoRun]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key === "Enter") {
        e.preventDefault();
        void doRun();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [doRun]);

  if (!project) return null;

  const diags = result?.diagnostics ?? [];

  const panes: DockPane[] = [
    {
      id: "schema",
      title: t("paneSchema"),
      content: (
          <div className="pane">
            <div className="pane-header">
              <span className="pane-title">{t("paneSchema")}</span>
              <span className="meta">{schemaFileMode ? t(schemas.length === 1 ? "schemaFilesOne" : "schemaFilesMany", { count: schemas.length }) : t("inline")}</span>
              <span className="spacer" />
              {schemaFileMode ? (
                <button
                  className="link-btn"
                  onClick={() => void actions.upsertRun(tab.projectId, { ...run, schemas: [] })}
                  title={t("useInlineSchemaTitle")}
                >
                  {t("useInline")}
                </button>
              ) : (
                <FilePickerField
                  project={project}
                  value=""
                  kinds={[FileKind.KindSchema]}
                  placeholder={t("useProjectFiles")}
                  className="link-btn"
                  onChange={(p) => void actions.upsertRun(tab.projectId, { ...run, schemas: [p] })}
                />
              )}
            </div>
            {schemaFileMode ? (
              <SchemaListEditor
                project={project}
                value={schemas}
                onChange={(next) => void actions.upsertRun(tab.projectId, { ...run, schemas: next })}
              />
            ) : (
              <div className="editor-wrap">
                <Editor
                  value={schemaInline}
                  onChange={(v) => void actions.upsertRun(tab.projectId, { ...run, schemaInline: v }, { debounceMs: 400 })}
                />
              </div>
            )}
          </div>
      ),
    },
    {
      id: "instance",
      title: t("paneInstance"),
      content: (
          <div className="pane">
            <div className="pane-header">
              <span className="pane-title">{t("paneInstance")}</span>
              <span className="meta">{instanceFileMode ? instancePath : t("inline")}</span>
              <span className="spacer" />
              {instanceFileMode ? (
                <button
                  className="link-btn"
                  onClick={() => void actions.upsertRun(tab.projectId, { ...run, instance: "" })}
                  title={t("useInlineInstanceTitle")}
                >
                  {t("useInline")}
                </button>
              ) : (
                <FilePickerField
                  project={project}
                  value=""
                  kinds={[FileKind.KindXML]}
                  placeholder={t("useProjectFile")}
                  className="link-btn"
                  onChange={(p) => void actions.upsertRun(tab.projectId, { ...run, instance: p })}
                />
              )}
            </div>
            <div className="editor-wrap">
              {instanceFileMode ? (
                <Editor value={instanceBuf.text} onChange={(v) => buffers.setText(tab.projectId, instancePath, v)} />
              ) : (
                <Editor
                  value={instanceInline}
                  onChange={(v) => void actions.upsertRun(tab.projectId, { ...run, instanceInline: v }, { debounceMs: 400 })}
                />
              )}
            </div>
          </div>
      ),
    },
    {
      id: "validation",
      title: t("paneValidation"),
      content: (
          <div className="pane output-pane">
            <div className="pane-header">
              <span className="pane-title">{t("paneValidation")}</span>
            </div>
            <div className="output-body output-body-scroll validation-result">
              {running && <div className="placeholder">{t("validating")}</div>}
              {!running && result && (
                <div className={result.valid ? "validity ok" : "validity bad"}>
                  {result.valid ? t("instanceValid") : t("instanceInvalid")}
                </div>
              )}
              {!running && !result && <div className="placeholder">{t("validateHint")}</div>}
            </div>
            <DiagnosticsList diagnostics={diags} />
          </div>
      ),
    },
  ];

  return (
    <>
      <div className="params-bar">
        <label className="auto">
          {t("version")}{" "}
          <select value={version} onChange={(e) => void actions.upsertRun(tab.projectId, { ...run, xsdVersion: e.target.value })}>
            <option value={XSDVersion.XSD10}>1.0</option>
            <option value={XSDVersion.XSD11}>1.1</option>
          </select>
        </label>
        <span className="spacer" />
        <button className="primary" onClick={() => void doRun()} disabled={running || !hasSchema}>
          {running ? t("validating") : t("validateButton", { shortcut: RUN_SHORTCUT })}
        </button>
        <label className="auto">
          <input type="checkbox" checked={autoRun} onChange={(e) => setAutoRun(e.target.checked)} /> {t("auto")}
        </label>
        {result && !running && (
          <span className={result.valid ? "valid-badge ok" : "valid-badge bad"}>
            {result.valid ? t("validBadge") : t("invalidBadge")} · {result.durationMs} ms
          </span>
        )}
      </div>

      <DockLayout storageKey="validate" panes={panes} arrange={arrangeValidate} />
    </>
  );
}
