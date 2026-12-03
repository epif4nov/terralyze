import test from "node:test";
import assert from "node:assert/strict";
import { prepare, inspectLine } from "../src/log.ts";

test("Невалидная дата и одинаковые начала повторных попыток", async () => {
  const start = JSON.stringify({ type: "apply_start", "@timestamp": "2026-02-30T00:00:00Z", hook: { resource: {addr:"a"} } });
  const result = await prepare(new Blob([start+"\n"+start]));
  assert.equal(result.events.length, 2);
  assert.equal(result.operations.length, 2);
  assert.equal(result.events[0].timestamp, undefined);
  assert.equal(result.operations[0].duration_ms, null);
});

test("Чувствительные значения скрываются по признаку sensitive", () => {
  const value = inspectLine('{"output":{"sensitive":true,"value":"control-secret"}}');
  assert.doesNotMatch(value.raw, /control-secret/);
});

test("UTC, ресурсы, перекрывающиеся операции и пропущенные границы", async () => {
  const hook = (resource, type, timestamp) =>
    JSON.stringify({
      type,
      "@timestamp": timestamp,
      hook: { resource: { addr: resource }, action: "create" },
    });
  const log = [
    hook("a", "apply_start", "2026-01-01T10:00:00+05:00"),
    hook("b", "apply_start"),
    hook("a", "apply_complete", "2026-01-01T05:00:04Z"),
    hook("b", "apply_complete", "2026-01-01T05:00:05Z"),
    hook("c", "apply_errored"),
  ].join("\n");
  const { operations } = await prepare(new Blob([log]));
  assert.deepEqual(
    operations.map((op) => [op.resource, op.duration_ms, op.event_ids]),
    [
      ["a", 4000, ["1", "3"]],
      ["b", null, ["2", "4"]],
      ["c", null, ["5"]],
    ],
  );
  assert.equal(operations[2].status, "error");
});
test("Группировка, поиск по сообщению, обезличивание и байтовая адресация", async () => {
  const msg =
    '{"@level":"error","@message":"Сбой","meta":{"token":"sensitive"}}';
  const result = await prepare(
    new Blob(["[WARN] retry\r\n" + msg + "\n" + msg + '\n{"incomplete":']),
  );
  assert.deepEqual(
    result.events.map((e) => [e.line_no, e.line_end, e.severity]),
    [
      [1, 1, "warning"],
      [2, 3, "error"],
      [4, 4, "info"],
    ],
  );
  const e = result.events[1];
  assert.equal(e.repeat_count, 2);
  assert.equal(e.message, "Сбой");
  assert.equal(
    inspectLine(await result.blob.slice(e.startByte, e.endByte).text()).value
      .meta.token,
    "[REDACTED]",
  );
  assert.doesNotMatch(await result.blob.text(), /sensitive/);
  assert.match(inspectLine('{"incomplete":').warning, /JSON/);
});
test("Пустой файл, двоичные данные, недопустимый UTF-8 и превышение лимита строки", async () => {
  for (const content of [
    "\n",
    "\0",
    new Uint8Array([0xff]),
    "x".repeat(1048577),
  ])
    await assert.rejects(prepare(new Blob([content])));
});
