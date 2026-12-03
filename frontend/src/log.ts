export type Severity = "info" | "warning" | "error";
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
