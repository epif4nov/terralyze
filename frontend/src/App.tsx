import { useEffect, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import { Results } from "./Results";
import type { Prepared, Severity } from "./log";
import "./style.css";

type Analysis = {
  analysis_id: string;
  expires_at: string;
  summary: Record<Severity, number>;
};
type Result = { analysis: Analysis; prepared: Prepared };
const maxBytes = 100_000_000;

function release(id: string) {
  void fetch("/api/analyses/" + encodeURIComponent(id), {
    method: "DELETE",
    cache: "no-store",
  }).catch(() => {});
}

function App() {
  const [file, setFile] = useState<File>();
  const [result, setResult] = useState<Result>();
  const [busy, setBusy] = useState(false);
  const [status, setStatus] = useState("");
  const [error, setError] = useState("");
  const input = useRef<HTMLInputElement>(null);
  const working = useRef(false);
  const cancelCurrent = useRef<() => void>(() => {});
  useEffect(() => () => cancelCurrent.current(), []);
  useEffect(() => {
    if (!result) return;
    const id = setTimeout(
      () => {
        setResult(undefined);
        setFile(undefined);
        setStatus("");
        setError("Срок анализа истёк. Загрузите файл заново.");
      },
      Math.max(0, Date.parse(result.analysis.expires_at) - Date.now()),
    );
    return () => {
      clearTimeout(id);
      release(result.analysis.analysis_id);
    };
  }, [result]);
  function choose(files: FileList | null) {
    if (working.current || !files?.length) return;
    setResult(undefined);
    setStatus("");
    setFile(undefined);
    const next = files[0];
    const problem =
      files.length !== 1
        ? "Выберите один файл."
        : !/\.(log|txt)$/i.test(next.name)
          ? "Выберите файл .log или .txt."
          : next.size > maxBytes
            ? "Размер файла превышает 100 МБ."
            : !next.size
              ? "Файл пуст."
              : "";
    setError(problem);
    if (!problem) setFile(next);
  }
  async function analyze() {
    if (!file || working.current) return;
    working.current = true;
    setBusy(true);
    setError("");
    setStatus("Подготовка файла…");
    try {
      const prepared = await new Promise<Prepared>((resolve, reject) => {
        const worker = new Worker(
          new URL("./prepare.worker.ts", import.meta.url),
          { type: "module" },
        );
        cancelCurrent.current = () => {
          worker.terminate();
          reject(new DOMException("Анализ отменён.", "AbortError"));
        };
        worker.onmessage = ({ data }) => {
          worker.terminate();
          data.error ? reject(Error(data.error)) : resolve(data.result);
        };
        worker.onerror = () => {
          worker.terminate();
          reject(Error("Не удалось обработать файл в браузере."));
        };
        worker.postMessage(file);
      });
      const analysis = await new Promise<Analysis>((resolve, reject) => {
        const xhr = new XMLHttpRequest();
        cancelCurrent.current = () => xhr.abort();
        xhr.onabort = () => reject(new DOMException("Анализ отменён.", "AbortError"));
        xhr.open("POST", "/api/analyze");
        xhr.responseType = "json";
        xhr.timeout = 180000;
        xhr.upload.onprogress = (e) =>
          setStatus(
            e.lengthComputable
              ? "Загрузка · " + Math.round((e.loaded / e.total) * 100) + "%"
              : "Загрузка…",
          );
        xhr.upload.onload = () => setStatus("Анализ на сервере…");
        xhr.onerror = () => reject(Error("Нет связи с сервером анализа."));
        xhr.ontimeout = () =>
          reject(Error("Сервер не ответил вовремя. Повторите анализ."));
        xhr.onload = () => {
          const value = xhr.response;
          if (
            xhr.status === 201 &&
            typeof value?.analysis_id === "string" &&
            Number.isFinite(Date.parse(value.expires_at)) &&
            ["error", "warning", "info"].every(
              (k) =>
                Number.isInteger(value.summary?.[k]) && value.summary[k] >= 0,
            )
          )
            resolve(value);
          else
            reject(
              Error(
                value?.message || "Сервер не смог вернуть результат анализа.",
              ),
            );
        };
        const form = new FormData();
        form.append(
          "file",
          prepared.blob,
          "terraform." + file.name.split(".").pop()!.toLowerCase(),
        );
        xhr.send(form);
      });
      setResult({ analysis, prepared });
      setStatus("");
    } catch (e) {
      if (e instanceof DOMException && e.name === "AbortError") {
        setStatus("Анализ отменён.");
      } else {
        setStatus("");
        setError(e instanceof Error ? e.message : "Не удалось обработать файл.");
      }
    } finally {
      cancelCurrent.current = () => {};
      working.current = false;
      setBusy(false);
    }
  }
  return (
    <>
      <header>
        <div>
          <strong>TerraLyze</strong>
          <span>Анализ логов Terraform</span>
        </div>
      </header>
      <main>
        <section
          className="upload"
          onDragOver={(e) => e.preventDefault()}
          onDrop={(e) => {
            e.preventDefault();
            choose(e.dataTransfer.files);
          }}
        >
          <div>
            <h1>{file ? file.name : "Загрузите Terraform-лог"}</h1>
            <p>
              {file
                ? (file.size / 1000).toLocaleString("ru") + " КБ"
                : "Перетащите файл .log или .txt до 100 МБ"}
            </p>
          </div>
          <div className="actions">
            <input
              hidden
              ref={input}
              type="file"
              accept=".txt,.log"
              onChange={(e) => {
                choose(e.target.files);
                e.target.value = "";
              }}
            />
            <button disabled={busy} onClick={() => input.current?.click()}>
              {file ? "Другой файл" : "Выбрать файл"}
            </button>
            {file && !result && (
              <button className="primary" disabled={busy} onClick={analyze}>
                Анализировать
              </button>
            )}
            {result && (
              <button
                onClick={() => {
                  setResult(undefined);
                  setFile(undefined);
                }}
              >
                Очистить
              </button>
            )}
            {busy && <button onClick={() => cancelCurrent.current()}>Отменить анализ</button>}
          </div>
        </section>
        <div role="status">{status}</div>
        {error && <p role="alert">{error}</p>}
        {result && (
          <div className="workspace">
            <nav className="sections" aria-label="Разделы анализа">
              <a href="#events">События лога</a>
              <a href="#operations">Операции</a>
            </nav>
            <div className="content">
              <Results
                data={result.prepared}
                summary={result.analysis.summary}
              />
            </div>
          </div>
        )}
      </main>
    </>
  );
}
createRoot(document.getElementById("root")!).render(<App />);
