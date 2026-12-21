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
const hclBlockStart = /^\s*[+~-]?\s*(?:resource|data)\s+"[^"]+"\s+"[^"]+"\s*\{\s*$/i;
function maskText(text: string): string {
  const cookies = text.replace(/\b((?:set-)?cookie\s*[:=]\s*)[^\r\n]*/gi, "$1[REDACTED]");
  const authorized = cookies.replace(/\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]+/gi, "$1 [REDACTED]");
  const uriSafe = authorized.replace(/\b([a-z][a-z0-9+.-]*:\/\/[^:/@\s]+:)[^@/\s]+(@)/gi, "$1[REDACTED]$2");
  if (!secretName.test(uriSafe) || !/[:=]/.test(uriSafe)) return uriSafe;
  return uriSafe.replace(
      /(?<![\w.-])((?:["']?[\w.-]*(?:password|passwd|secret|token|authorization|api[_-]?key|private[_-]?key|access[_-]?key|credential|cookie)[\w.-]*["']?)\s*[:=]\s*)("(?:\\.|[^"\\])*(?:"|$)|'(?:\\.|[^'\\])*(?:'|$)|[^\s,;}]+)/gi,
      '$1"[REDACTED]"',
    );
}

export function inspectLine(raw: string) {
  const object = raw.indexOf("{");
  if (object >= 0 && hclBlockStart.test(raw)) return { raw: maskText(raw) };
  const array = /(?:^|[:=])\s*(\[)(?=\s*[{"[\d\]tfn-])/.exec(raw);
  const arrayStart = array ? array.index + array[0].length - 1 : -1;
  const jsonStart = object < 0 ? arrayStart : arrayStart < 0 ? object : Math.min(object, arrayStart);
  if (jsonStart < 0) return { raw: maskText(raw) };
  const closing = raw[jsonStart] === "{" ? "}" : "]";
  const end = raw.lastIndexOf(closing);
  try {
    const parsed = JSON.parse(raw.slice(jsonStart, end + 1), (key, v) =>
      v && typeof v === "object" && v.sensitive === true
        ? { sensitive: true, value: "[REDACTED]" }
        : secretName.test(key)
          ? "[REDACTED]"
          : typeof v === "string"
            ? maskText(v)
            : v,
    );
    const prefix = raw.slice(0, jsonStart);
    const key = /([\w.-]+)["']?\s*[:=]\s*$/.exec(prefix)?.[1];
    const value = key && secretName.test(key) ? "[REDACTED]" : parsed;
    return {
      raw:
        maskText(prefix) +
        JSON.stringify(value) +
        maskText(raw.slice(end + 1)),
      value,
    };
  } catch {
    return { raw: maskText(raw.slice(0, jsonStart)) + "{[REDACTED]", warning: "Некорректный фрагмент JSON" };
  }
}
