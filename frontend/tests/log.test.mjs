import test from "node:test";
import assert from "node:assert/strict";
import { inspectLine } from "../src/log.ts";

test("Маскирование вложенных JSON-полей и sensitive", () => {
  const result = inspectLine(
    '{"token":"private","nested":{"sensitive":true,"value":"hidden"}}',
  );
  assert.doesNotMatch(result.raw, /private|hidden/);
  assert.equal(result.value.token, "[REDACTED]");
  assert.equal(result.value.nested.value, "[REDACTED]");
});
test("Маскирование текстовых данных и предупреждение о повреждённом JSON", () => {
  assert.doesNotMatch(inspectLine("Error token=secret").raw, /secret/);
  assert.match(inspectLine('{"broken":').warning, /JSON/);
});
