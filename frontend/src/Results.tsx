import { useEffect, useMemo, useState } from "react";
import {
  inspectLine,
  type Prepared,
  type Severity,
  type LogEvent,
} from "./log";
import { Timeline } from "./Timeline";

const labels = {
  error: "Ошибки",
  warning: "Предупреждения",
  info: "Информация",
};
const pageSize = 40;
function Tree({ value, label = "JSON" }: { value: unknown; label?: string }) {
  const [open, setOpen] = useState(label === "JSON");
  const [visible, setVisible] = useState(50);
  if (value === null || typeof value !== "object")
    return (
      <div className="leaf">
        {label}: {JSON.stringify(value)}
      </div>
    );
  const entries = Object.entries(value);
  return (
    <details open={open} onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary>
        {label} · {entries.length}
      </summary>
      {open &&
        entries.slice(0, visible).map(([key, child]) => (
          <Tree key={key} label={key} value={child} />
        ))}
      {open && entries.length > visible && <button onClick={() => setVisible(visible + 50)}>Ещё 50 полей</button>}
    </details>
  );
}
export function Results({
  data,
  summary,
}: {
  data: Prepared;
  summary: Record<Severity, number>;
}) {
  const [level, setLevel] = useState("");
  const [query, setQuery] = useState("");
  const [page, setPage] = useState(0);
  const [selected, select] = useState<LogEvent>();
  const [detail, setDetail] = useState<ReturnType<typeof inspectLine>>();
  const [copyStatus, setCopyStatus] = useState("");
  const problemEvents = useMemo(() => data.events.filter(e => e.severity !== "info"), [data]);
  const items = useMemo(() => {
    const term = query.trim().toLowerCase();
    return data.events.filter(
      (e) =>
        (!level || e.severity === level) &&
        (!term || (e.message + " " + e.resource).toLowerCase().includes(term)),
    );
  }, [data, level, query]);
  useEffect(() => {
    let current = true;
    setDetail(undefined);
    setCopyStatus("");
    if (selected)
      data.blob
        .slice(selected.startByte, selected.endByte)
        .text()
        .then((line) => {
          if (current) setDetail(inspectLine(line));
        });
    return () => {
      current = false;
    };
  }, [selected, data]);
  function jump(id: string) {
    const index = data.events.findIndex((e) => e.event_id === id);
    if (index < 0) return;
    setLevel("");
    setQuery("");
    setPage(Math.floor(index / pageSize));
    select(data.events[index]);
    requestAnimationFrame(() =>
      document
        .getElementById("event-" + id)
        ?.scrollIntoView({ block: "center" }),
    );
  }
  return (
    <>
      <Timeline operations={data.operations} jump={jump} />
      <div className="analysis-middle"><section className="json-panel"><h2>JSON-данные</h2>{selected && detail ? <><p>Строка {selected.line_no} · {selected.resource || "ресурс не указан"}</p><pre>{detail.raw}</pre>{detail.warning && <p role="status">{detail.warning}</p>}<button onClick={async () => { try { await navigator.clipboard.writeText(detail.raw); setCopyStatus("Скопировано"); } catch { setCopyStatus("Копирование недоступно. Выделите текст вручную."); } }}>Копировать строку</button><p role="status">{copyStatus}</p>{detail.value !== undefined && <Tree key={selected.event_id} value={detail.value} />}</> : <p>Выберите событие, чтобы посмотреть его данные.</p>}</section>
      <section className="problems"><h2>Проблемы и важные события</h2>{problemEvents.slice(0,20).map(e => <button className={"problem " + e.severity} key={e.event_id} onClick={() => jump(e.event_id)}><b>{e.severity === "error" ? "Ошибка" : "Предупреждение"} · строка {e.line_no}</b><span>{e.message}</span></button>)}{problemEvents.length > 20 && <p>Ещё событий: {problemEvents.length - 20}. Используйте фильтр ниже.</p>}{!summary.error && !summary.warning && <p>Ошибок и предупреждений не найдено.</p>}</section></div>
      <div className="metrics">
        {(Object.keys(labels) as Severity[]).map((key) => (
          <button
            className={"metric " + key}
            key={key}
            onClick={() => {
              setLevel(key);
              setPage(0);
              select(undefined);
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
            onChange={(e) => {
              setQuery(e.target.value);
              setPage(0);
              select(undefined);
            }}
          />
          <select
            aria-label="Уровень события"
            value={level}
            onChange={(e) => {
              setLevel(e.target.value);
              setPage(0);
              select(undefined);
            }}
          >
            <option value="">Все уровни</option>
            {Object.entries(labels).map(([v, name]) => (
              <option key={v} value={v}>
                {name}
              </option>
            ))}
          </select>
        </div>
        {!items.length && <p>Подходящих событий нет.</p>}
        {items.slice(page * pageSize, (page + 1) * pageSize).map((e) => (
          <button
            id={"event-" + e.event_id}
            className={"event " + e.severity}
            key={e.event_id}
            aria-pressed={e === selected}
            onClick={() => select(e)}
          >
            <span>
              Стр. {e.line_no}
              {e.repeat_count > 1 && "–" + e.line_end}
            </span>
            <time>{e.timestamp ? new Date(e.timestamp).toLocaleString("ru-RU") : "Нет времени"}</time>
            <b>{e.severity.toUpperCase()}</b>
            <span>
              {e.message}
              {e.repeat_count > 1 && " ×" + e.repeat_count}
            </span>
          </button>
        ))}
        {items.length > pageSize && (
          <nav>
            <button disabled={!page} onClick={() => setPage(page - 1)}>
              Назад
            </button>
            {page + 1} / {Math.ceil(items.length / pageSize)}
            <button
              disabled={(page + 1) * pageSize >= items.length}
              onClick={() => setPage(page + 1)}
            >
              Далее
            </button>
          </nav>
        )}
      </section>
    </>
  );
}
