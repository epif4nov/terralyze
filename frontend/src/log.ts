export type Severity = "info" | "warning" | "error";
export type LogEvent = {
  event_id: string;
  line_no: number;
  line_end: number;
  repeat_count: number;
  severity: Severity;
  message: string;
  resource: string;
  timestamp?: string;
  startByte: number;
  endByte: number;
};
export type Operation = {
  operation_id: string;
  resource: string;
  action: string;
  status: "running" | "success" | "error" | "unknown";
  start?: string;
  end?: string;
  duration_ms: number | null;
  event_ids: string[];
};

const secretName =
  /password|passwd|secret|token|authorization|api[_-]?key|private[_-]?key|access[_-]?key|credential|cookie/i;
function maskText(text: string): string {
  return text
    .replace(/\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]+/gi, "$1 [REDACTED]")
    .replace(
      /((?:["']?[\w.-]*(?:password|passwd|secret|token|authorization|api[_-]?key|private[_-]?key|access[_-]?key|credential|cookie)[\w.-]*["']?)\s*[:=]\s*)("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\s,;}]+)/gi,
      '$1"[REDACTED]"',
    );
}

export function inspectLine(raw: string) {
  const opening = raw.search(/[[{]/);
  const jsonStart =
    opening >= 0 &&
    /^\[(?:TRACE|DEBUG|INFO|WARN(?:ING)?|ERROR)\]/i.test(raw.slice(opening))
      ? raw.indexOf("{", opening)
      : opening;
  if (jsonStart < 0) return { raw: maskText(raw) };
  const closing = raw[jsonStart] === "{" ? "}" : "]";
  const end = raw.lastIndexOf(closing);
  try {
    const value = JSON.parse(raw.slice(jsonStart, end + 1), (key, v) =>
      v && typeof v === "object" && v.sensitive === true
        ? { sensitive: true, value: "[REDACTED]" }
        : secretName.test(key)
        ? "[REDACTED]"
        : typeof v === "string"
          ? maskText(v)
          : v,
    );
    return {
      raw:
        maskText(raw.slice(0, jsonStart)) +
        JSON.stringify(value) +
        maskText(raw.slice(end + 1)),
      value,
    };
  } catch {
    return { raw: maskText(raw), warning: "Некорректный фрагмент JSON" };
  }
}

function time(value: unknown): string | undefined {
  if (
    typeof value !== "string" ||
    !/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:?\d\d)$/.test(
      value,
    )
  )
    return;
  const ms = Date.parse(value);
  const date = value.slice(0, 10);
  const calendar = new Date(date + "T00:00:00Z");
  if (!Number.isFinite(calendar.getTime()) || calendar.toISOString().slice(0, 10) !== date) return;
  if (Number.isFinite(ms)) return new Date(ms).toISOString();
}

export async function prepare(file: Blob) {
  if (file.size > 100_000_000) throw Error("Размер файла превышает 100 МБ.");
  const reader = file.stream().getReader();
  const decoder = new TextDecoder("utf-8", { fatal: true });
  const encoder = new TextEncoder();
  const chunks: BlobPart[] = [];
  const events: LogEvent[] = [];
  const operations: Operation[] = [];
  const active = new Map<string, Operation>();
  let output = "",
    offset = 0,
    line = 0,
    records = 0,
    previous = "",
    pem = false;
  function consume(input: string, terminated: boolean) {
    line++;
    if (encoder.encode(input).length > 1048576)
      throw Error("Строка длиннее 1 МиБ.");
    if (input.includes("\0")) throw Error("Требуется текстовый файл UTF-8.");
    if (/-----BEGIN [\w ]*PRIVATE KEY-----/.test(input)) pem = true;
    const safe = inspectLine(
      pem ? "[REDACTED]" : input.replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, ""),
    );
    if (/-----END [\w ]*PRIVATE KEY-----/.test(input)) pem = false;
    const startByte = offset;
    const endByte = startByte + encoder.encode(safe.raw).length;
    offset = endByte + Number(terminated);
    output += safe.raw + (terminated ? "\n" : "");
    if (output.length >= 262144) {
      chunks.push(output);
      output = "";
    }
    const body = safe.raw.trim().replace(/^[│╵╷ ]+/, "");
    if (!body) {
      previous = "";
      return;
    }
    if (++records > 500000) throw Error("В файле больше 500 000 записей.");
    const record = body.startsWith("{") ? safe.value : undefined;
    const stamp = time(record?.["@timestamp"] ?? body.split(/\s+/, 1)[0]);
    const plain = body.replace(/^\d{4}-\S+\s+/, "");
    const level = String(
      record?.diagnostic?.severity ??
        record?.["@level"] ??
        plain
          .match(/^(?:\[(\w+)\]|(\w+):)/)
          ?.slice(1)
          .find(Boolean) ??
        "",
    ).toLowerCase();
    const severity =
      level === "error"
        ? "error"
        : /^(warn|warning)$/.test(level)
          ? "warning"
          : "info";
    const message = String(
      record?.["@message"] ||
        record?.diagnostic?.summary ||
        record?.type ||
        safe.raw,
    );
    const textOp = plain.match(
      /^(.+?):\s+(Creating|Modifying|Destroying|Reading|Creation complete|Modifications complete|Destruction complete|Read complete)\b/i,
    );
    const resource = String(
      record?.hook?.resource?.addr ??
        record?.diagnostic?.address ??
        record?.change?.resource?.addr ??
        textOp?.[1] ??
        "",
    );
    const last = events.at(-1);
    const operationRecord = /^(apply|provision|refresh|ephemeral_op)_(start|complete|errored)$/.test(String(record?.type ?? ""));
    if (previous === safe.raw && last && !operationRecord && !textOp) {
      last.line_end = line;
      last.repeat_count++;
      return;
    }
    previous = safe.raw;
    const event_id = String(line);
    events.push({
      event_id,
      line_no: line,
      line_end: line,
      repeat_count: 1,
      severity,
      resource,
      timestamp: stamp,
      message,
      startByte,
      endByte,
    });
    const type = String(record?.type ?? "");
    const hook = type.match(
      /^(apply|provision|refresh|ephemeral_op)_(start|complete|errored)$/,
    );
    if (!resource || (!hook && !textOp)) return;
    const verb = textOp?.[2].toLowerCase() || "";
    const phase =
      hook?.[2] ?? (verb.includes("complete") ? "complete" : "start");
    const action = String(
      record?.hook?.action ??
        (verb.startsWith("creat")
          ? "create"
          : verb.startsWith("modif")
            ? "update"
            : verb.startsWith("destr")
              ? "delete"
              : verb.startsWith("read")
                ? "read"
                : hook?.[1]),
    );
    const key = JSON.stringify([
      resource,
      hook?.[1] || "text",
      record?.hook?.provisioner || "",
    ]);
    let operation = phase === "start" ? undefined : active.get(key);
    if (!operation) {
      operation = {
        operation_id: event_id,
        resource,
        action,
        status: "unknown",
        duration_ms: null,
        event_ids: [],
      };
      operations.push(operation);
      if (operations.length > 50000)
        throw Error("В файле больше 50 000 операций.");
    }
    operation.event_ids.push(event_id);
    if (phase === "start") {
      operation.start = stamp;
      operation.status = "running";
      active.set(key, operation);
    } else {
      active.delete(key);
      operation.end = stamp;
      operation.status = phase === "errored" ? "error" : "success";
      if (operation.start && stamp) {
        const elapsed = Date.parse(stamp) - Date.parse(operation.start);
        if (elapsed >= 0) operation.duration_ms = elapsed;
      }
    }
  }
  let pending = "";
  while (true) {
    const { value, done } = await reader.read();
    const lines = (pending + decoder.decode(value, { stream: !done })).split(
      "\n",
    );
    pending = lines.pop()!;
    for (const item of lines) consume(item.replace(/\r$/, ""), true);
    if (pending.length > 1048577) throw Error("Строка длиннее 1 МиБ.");
    if (done) break;
  }
  if (pending) consume(pending.replace(/\r$/, ""), false);
  if (!events.length) throw Error("Файл не содержит записей.");
  chunks.push(output);
  return { blob: new Blob(chunks, { type: "text/plain" }), events, operations };
}
export type Prepared = Awaited<ReturnType<typeof prepare>>;
