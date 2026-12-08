import { inspectLine } from "./log";
self.onmessage = async ({ data }: MessageEvent<File>) => {
  try {
    const reader = data.stream().getReader();
    const decoder = new TextDecoder("utf-8", { fatal: true });
    const encoder = new TextEncoder();
    const chunks: BlobPart[] = [];
    let pending = "",
      output = "",
      pem = false;
    const processLine = (line: string, terminated: boolean) => {
      if (encoder.encode(line).length > 1048576)
        throw new Error("Строка длиннее 1 МиБ.");
      if (line.includes("\0"))
        throw new Error("Требуется текстовый файл UTF-8.");
      if (/-----BEGIN [\w ]*PRIVATE KEY-----/.test(line)) pem = true;
      const safe = pem ? "[REDACTED]" : inspectLine(line).raw;
      if (/-----END [\w ]*PRIVATE KEY-----/.test(line)) pem = false;
      output += safe + (terminated ? "\n" : "");
      if (output.length >= 262144) {
        chunks.push(output);
        output = "";
      }
    };
    while (true) {
      const { value, done } = await reader.read();
      const lines = (pending + decoder.decode(value, { stream: !done })).split(
        "\n",
      );
      pending = lines.pop()!;
      for (const line of lines) processLine(line.replace(/\r$/, ""), true);
      if (pending.length > 1048577) throw new Error("Строка длиннее 1 МиБ.");
      if (done) break;
    }
    if (pending) processLine(pending.replace(/\r$/, ""), false);
    chunks.push(output);
    self.postMessage({ result: new Blob(chunks, { type: "text/plain" }) });
  } catch (error) {
    self.postMessage({
      error:
        error instanceof TypeError
          ? "Требуется текстовый файл UTF-8."
          : String((error as Error).message),
    });
  }
};
