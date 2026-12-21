import { useEffect, useRef, useState } from "react";
import type { Operation, Severity } from "./log";
import { Timeline, type TimeBounds } from "./Timeline";

type Event = {
  event_id: string;
  line_no: number;
  line_end: number;
  repeat_count: number;
  severity: Severity;
  message: string;
  resource?: string;
  timestamp?: string;
  json?: unknown;
  parse_warning?: string;
};
type Page<T> = {
  items: T[];
  next_cursor: string | null;
  prev_cursor?: string | null;
  page_number?: number;
};
const labels: Record<Severity, string> = {
  error: "Ошибки",
  warning: "Предупреждения",
  info: "Информация",
};
function Tree({ value, label = "JSON" }: { value: unknown; label?: string }) {
  const [visible, setVisible] = useState(50);
  if (value === null || typeof value !== "object")
    return (
      <div className="leaf">
        {label}: {JSON.stringify(value)}
      </div>
    );
  const entries = Object.entries(value);
  return (
    <details open={label === "JSON" || undefined}>
      <summary>
        {label} · {entries.length}
      </summary>
      {entries.slice(0, visible).map(([key, child]) => (
        <Tree key={key} label={key} value={child} />
      ))}
      {entries.length > visible && (
        <button onClick={() => setVisible(visible + 50)}>Ещё 50 полей</button>
      )}
    </details>
  );
}
export function Results({
  analysisId,
  summary,
  onExpired,
}: {
  analysisId: string;
  summary: Record<Severity, number>;
  onExpired: () => void;
}) {
  const [level, setLevel] = useState("");
  const [mode, setMode] = useState("");
  const [exclude, setExclude] = useState("");
  const [blocked, setBlocked] = useState("");
  const [query, setQuery] = useState("");
  const [applied, setApplied] = useState("");
  const [cursor, setCursor] = useState<string | null>(null);
  const [around, setAround] = useState<string | null>(null);
  const [history, setHistory] = useState<(string | null)[]>([]);
  const [events, setEvents] = useState<Page<Event>>({
    items: [],
    next_cursor: null,
  });
  const [problems, setProblems] = useState<Event[]>([]);
  const [problemCount, setProblemCount] = useState(0);
  const [selected, setSelected] = useState<Event>();
  const [opPage, setOpPage] = useState<Page<Operation> & { time_bounds: TimeBounds | null }>({
    items: [],
    next_cursor: null,
    time_bounds: null,
  });
  const [opsCursor, setOpsCursor] = useState<string | null>(null);
  const opsNext = opPage.next_cursor;
  const [error, setError] = useState("");
  const expired = useRef(onExpired);
  expired.current = onExpired;
  const base = "/api/analyses/" + encodeURIComponent(analysisId);
  async function get<T>(path: string, signal?: AbortSignal): Promise<T> {
    const response = await fetch(base + path, { signal, cache: "no-store" });
    if (response.status === 410) {
      expired.current();
      throw new Error("Срок анализа истёк.");
    }
    if (!response.ok)
      throw new Error("Не удалось получить результаты анализа.");
    return response.json();
  }
  useEffect(() => {
    if (query === applied && exclude === blocked) return;
    const timer = setTimeout(() => {
      setApplied(query);
      setBlocked(exclude);
      setSelected(undefined);
      setCursor(null);
      setAround(null);
      setHistory([]);
    }, 250);
    return () => clearTimeout(timer);
  }, [query, applied, exclude, blocked]);
  useEffect(() => {
    const controller = new AbortController();
    const params = new URLSearchParams({ limit: "40" });
    if (level) params.set("level", level);
    if (applied) params.set("query", applied);
    if (mode && applied) params.set("mode", mode);
    if (blocked) params.set("exclude", blocked);
    if (cursor) params.set("cursor", cursor);
    if (around) params.set("around", around);
    get<Page<Event>>("/events?" + params, controller.signal)
      .then((result) => {
        setEvents(result);
        if (around) {
          setSelected(result.items.find(e => e.event_id === around));
          document.getElementById("events")?.scrollIntoView();
        }
        setError("");
      })
      .catch((e) => {
        if (e.name !== "AbortError") setError(e.message);
      });
    return () => controller.abort();
  }, [analysisId, level, applied, mode, blocked, cursor, around]);
  useEffect(() => {
    const controller = new AbortController();
    Promise.all([
      get<Page<Event>>("/events?level=error&limit=20", controller.signal),
      get<Page<Event>>("/events?level=warning&limit=20", controller.signal),
    ])
      .then(([errors, warnings]) => {
        const combined = [...errors.items, ...warnings.items].sort(
          (a, b) => a.line_no - b.line_no,
        );
        setProblems(combined.slice(0, 20));
        setProblemCount(summary.error + summary.warning);
      })
      .catch((e) => {
        if (e.name !== "AbortError") setError(e.message);
      });
    return () => controller.abort();
  }, [analysisId]);
  useEffect(() => {
    const controller = new AbortController();
    const params = new URLSearchParams({ limit: "500" });
    if (opsCursor) params.set("cursor", opsCursor);
    get<Page<Operation> & {time_bounds: TimeBounds | null}>("/operations?" + params, controller.signal)
      .then((p) => {
        setOpPage(p);
      })
      .catch((e) => {
        if (e.name !== "AbortError") setError(e.message);
      });
    return () => controller.abort();
  }, [analysisId, opsCursor]);
  function jump(id: string) {
    setLevel("");
    setMode("");
    setExclude("");
    setBlocked("");
    setQuery("");
    setApplied("");
    setHistory([]);
    setCursor(null);
    setAround(id);
    if (id === around) {
      setSelected(events.items.find(e => e.event_id === id));
      document.getElementById("events")?.scrollIntoView();
    }
  }
  return (
    <>
      {error && <p role="alert">{error}</p>}
      <Timeline
        key={opsCursor ?? "first"}
        operations={opPage.items}
        bounds={opPage.time_bounds}
        jump={jump}
      />
      {opsNext && (
        <button onClick={() => setOpsCursor(opsNext)}>
          Следующие операции
        </button>
      )}
      {opsCursor && (
        <button onClick={() => setOpsCursor(null)}>К первым операциям</button>
      )}
      <div className="analysis-middle">
        <section className="json-panel">
          <h2>JSON-данные</h2>
          {selected ? (
            <>
              <p>
                Строка {selected.line_no} ·{" "}
                {selected.resource || "ресурс не указан"}
              </p>
              <pre>{selected.message}</pre>
              {selected.parse_warning && (
                <p role="status">{selected.parse_warning}</p>
              )}
              {selected.json !== undefined && (
                <Tree key={selected.event_id} value={selected.json} />
              )}
              <button
                onClick={() =>
                  navigator.clipboard.writeText(
                    selected.json === undefined
                      ? selected.message
                      : JSON.stringify(selected.json, null, 2),
                  )
                }
              >
                Копировать строку
              </button>
            </>
          ) : (
            <p>Выберите событие, чтобы посмотреть его данные.</p>
          )}
        </section>
        <section className="problems">
          <h2>Проблемы и важные события</h2>
          {problems.map((e) => (
            <button
              className={"problem " + e.severity}
              key={e.event_id}
              onClick={() => jump(e.event_id)}
            >
              <b>
                {e.severity === "error" ? "Ошибка" : "Предупреждение"} · строка{" "}
                {e.line_no}
              </b>
              <span>{e.message}</span>
            </button>
          ))}
          {problemCount > problems.length && (
            <p>Всего сообщений: {problemCount}. Используйте фильтр ниже.</p>
          )}
          {!problemCount && <p>Ошибок и предупреждений не найдено.</p>}
        </section>
      </div>
      <div className="metrics">
        {(Object.keys(labels) as Severity[]).map((key) => (
          <button
            className={"metric " + key}
            key={key}
            onClick={() => {
              setLevel(key);
              setCursor(null);
              setAround(null);
              setHistory([]);
            }}
          >
            <span>{labels[key]}</span>
            <b>{summary[key]}</b>
          </button>
        ))}
      </div>
      <section id="events">
        <h2>Логи — структурированный вид</h2>
        <div className="filters">
          <input
            aria-label="Поиск по событиям"
            placeholder="Поиск по сообщению или ресурсу"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <select
            aria-label="Уровень события"
            value={level}
            onChange={(e) => {
              setLevel(e.target.value);
              setCursor(null);
              setAround(null);
              setHistory([]);
            }}
          >
            <option value="">Все уровни</option>
            {Object.entries(labels).map(([key, name]) => (
              <option key={key} value={key}>
                {name}
              </option>
            ))}
          </select>
        </div>
        <div className="filters">
          <input type="search" aria-label="Исключить фразу" placeholder="Исключить фразу"
            value={exclude} onChange={(e) => setExclude(e.target.value)} />
          <select aria-label="Режим поиска" value={mode} onChange={(e) => {
            setMode(e.target.value);
            setCursor(null);
            setAround(null);
            setSelected(undefined);
            setHistory([]);
          }}>
            <option value="">Точная фраза</option>
            <option value="all">Все слова (до 16)</option>
            <option value="any">Любое слово (до 16)</option>
          </select>
        </div>
        <button type="button" onClick={() => {
          setLevel(""); setMode(""); setQuery(""); setApplied("");
          setExclude(""); setBlocked(""); setCursor(null); setAround(null);
          setHistory([]); setSelected(undefined);
        }}>Сбросить фильтры</button>
        {!events.items.length && <p>Подходящих событий нет.</p>}
        {events.items.map((e) => (
          <button
            id={"event-" + e.event_id}
            className={"event " + e.severity}
            key={e.event_id}
            aria-pressed={e.event_id === selected?.event_id}
            onClick={() => setSelected(e)}
          >
            <span>
              Стр. {e.line_no}
              {e.repeat_count > 1 && "–" + e.line_end}
            </span>
            <time>
              {e.timestamp
                ? new Date(e.timestamp).toLocaleString("ru-RU")
                : "Нет времени"}
            </time>
            <b>{e.severity.toUpperCase()}</b>
            <span>
              {e.message}
              {e.repeat_count > 1 && " ×" + e.repeat_count}
            </span>
          </button>
        ))}
        {(history.length > 0 || events.prev_cursor || events.next_cursor) && (
          <nav>
            <button
              disabled={!history.length && !events.prev_cursor}
              onClick={() => {
                setAround(null);
                setCursor(events.prev_cursor ?? history[history.length - 1] ?? null);
                setHistory(history.slice(0, -1));
              }}
            >
              Назад
            </button>
            {events.page_number ?? history.length + 1}
            <button
              disabled={!events.next_cursor}
              onClick={() => {
                setAround(null);
                if (!events.page_number) setHistory([...history, cursor]);
                setCursor(events.next_cursor);
              }}
            >
              Далее
            </button>
          </nav>
        )}
      </section>
    </>
  );
}
