import { useEffect, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import { Results } from "./Results";
import type { Severity } from "./log";
import "./style.css";

type Analysis = {
  analysis_id: string;
  expires_at: string;
  summary: Record<Severity, number>;
};
type Result = { analysis: Analysis };
const maxBytes = 100_000_000;

function release(id: string) {
  void fetch("/api/analyses/" + encodeURIComponent(id), {
    method: "DELETE",
    cache: "no-store",
  }).catch(() => {});
}

function App() {
  const [page, setPage] = useState("Главная");
  const [menu, setMenu] = useState(true);
  const [completedAt, setCompletedAt] = useState<Date>();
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
      const prepared = await new Promise<Blob>((resolve, reject) => {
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
        xhr.onabort = () =>
          reject(new DOMException("Анализ отменён.", "AbortError"));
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
          prepared,
          "terraform." + file.name.split(".").pop()!.toLowerCase(),
        );
        xhr.send(form);
      });
      setResult({ analysis });
      setCompletedAt(new Date());
      setPage("Анализ");
      setStatus("");
    } catch (e) {
      if (e instanceof DOMException && e.name === "AbortError") {
        setStatus("Анализ отменён.");
      } else {
        setStatus("");
        setError(
          e instanceof Error ? e.message : "Не удалось обработать файл.",
        );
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
          <button
            aria-label="Переключить меню"
            aria-expanded={menu}
            onClick={() => setMenu(!menu)}
          >
            ☰
          </button>
          <strong className="brand"><svg viewBox="0 0 64 64" aria-hidden="true"><path d="M8 47 20 24l9 15 9-22 18 30H8Z"/><circle cx="49" cy="15" r="3"/></svg>TerraLyze</strong>
          <span>Анализ логов Terraform</span>
        </div>
      </header>
      <div className="app-layout">
        <aside className={"sidebar " + (menu ? "" : "collapsed")}>
          <nav aria-label="Разделы">
            {[
              ["Главная", "⌂"],
              ["Анализ", "◫"],
              ["Документация", "▤"],
              ["О проекте", "ⓘ"],
            ].map(([name, icon]) => (
              <button
                key={name}
                aria-label={name}
                title={name}
                aria-current={page === name ? "page" : undefined}
                onClick={() => setPage(name)}
              >
                <span aria-hidden="true">{icon}</span>
                {menu && <span> {name}</span>}
              </button>
            ))}
          </nav>
        </aside>
        <main>
          {page === "Главная" && (
            <div className="home">
              <section
                className="upload"
                onDragOver={(e) => e.preventDefault()}
                onDrop={(e) => {
                  e.preventDefault();
                  choose(e.dataTransfer.files);
                }}
              >
                <div>
                  <img className="home-logo" src="/logo.svg" alt="TerraLyze" />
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
                  <button
                    disabled={busy}
                    onClick={() => input.current?.click()}
                  >
                    {file ? "Другой файл" : "Выбрать файл"}
                  </button>
                  {file && !result && (
                    <button
                      className="primary"
                      disabled={busy}
                      onClick={analyze}
                    >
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
                  {busy && (
                    <button onClick={() => cancelCurrent.current()}>
                      Отменить анализ
                    </button>
                  )}
                </div>
              </section>
              <div role="status">{status}</div>
              {error && <p role="alert">{error}</p>}
              <details className="instructions">
                <summary>Как пользоваться инструментом?</summary>
                <p>
                  Выберите лог .log или .txt размером до 100 МБ и нажмите
                  «Анализировать». После обработки откроются события и диаграмма
                  операций.
                </p>
              </details>
              {result && completedAt && (
                <button
                  className="last-analysis"
                  onClick={() => setPage("Анализ")}
                >
                  Последний анализ · {completedAt.toLocaleString("ru-RU")}
                </button>
              )}
            </div>
          )}
          {page === "Анализ" && !result && (
            <section>
              <h1>Анализ</h1>
              <p>Загрузите файл на главной странице.</p>
              <button onClick={() => setPage("Главная")}>Загрузить лог</button>
            </section>
          )}
          {page === "Анализ" && result && (
            <div className="workspace">
              <div className="content">
                <Results
                  analysisId={result.analysis.analysis_id}
                  onExpired={() => {
                    setResult(undefined);
                    setFile(undefined);
                    setPage("Главная");
                    setError("Срок анализа истёк. Загрузите файл заново.");
                  }}
                  summary={result.analysis.summary}
                />
              </div>
            </div>
          )}
          {page === "Документация" && (
            <section className="prose">
              <h1>Документация</h1>
              <h2>Назначение</h2>
              <p>
                TerraLyze помогает исследовать события и операции Terraform.
              </p>
              <h2>Получение и загрузка логов</h2>
              <p>
                Сохраните вывод Terraform в текстовый файл .log или .txt.
                Поддерживаются текстовые сообщения и JSONL machine-readable UI.
                Максимальный размер — 100 МБ, строка — до 1 МиБ.
              </p>
              <h2>Анализ</h2>
              <p>
                Загрузите файл на главной странице. Используйте поиск и фильтр
                уровня для поиска событий. Нажмите строку, чтобы открыть JSON,
                или операцию, чтобы перейти к её событиям. Диаграмма показывает
                операции с известным началом и концом.
              </p>
              <h2>Безопасность</h2>
              <p>
                Перед отправкой браузер маскирует некоторые известные типы
                секретов. Автоматическое маскирование не гарантирует обнаружение
                всех чувствительных данных. Используйте заранее обезличенные
                логи. Результат хранится в памяти вкладки до 15 минут.
              </p>
            </section>
          )}
          {page === "О проекте" && (
            <section className="prose">
              <h1>О проекте</h1>
              <p>TerraLyze — инструмент для анализа логов Terraform.</p>
              <ul>
                <li>
                  <b>Назначение.</b> Помощь в разборе ошибок и долгих операций.
                </li>
                <li>
                  <b>Проблема.</b> Поиск причин в больших текстовых логах
                  требует времени.
                </li>
                <li>
                  <b>Возможности.</b> Сводка, фильтры, JSON и временная
                  диаграмма. Стек — Go, React и ECharts.
                </li>
                <li>
                  <b>Команда.</b> Проект разрабатывается в рамках проектного
                  обучения УрФУ.
                </li>
              </ul>
            </section>
          )}
        </main>
      </div>
    </>
  );
}
createRoot(document.getElementById("root")!).render(<App />);
