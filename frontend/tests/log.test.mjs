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

test("До отправки скрываются чувствительные контейнеры и неполный JSON", () => {
  for (const line of [
    'password={"nested":"privateValue"}',
    '[INFO] token=[{"data":"privateValue"}]',
    '{"x":{"sensitive":true,"value":"privateValue"}',
    '{"a":[{"api_key":"privateValue"},{"sensitive":true,"value":["privateValue"]}]}',
  ]) assert.doesNotMatch(inspectLine(line).raw, /privateValue/);
});

test("Открывающая скобка блока Terraform не считается повреждённым JSON", () => {
  const line = '  + resource "terraform_data" "demo" {';
  const result = inspectLine(line);
  assert.equal(result.raw, line);
  assert.equal(result.warning, undefined);
  assert.doesNotMatch(inspectLine('password={"value":"privateValue"').raw, /privateValue/);
});

test("Переменные Terraform и облачные ключи скрыты до отправки", () => {
  for (const line of [
    'TF_VAR_password="insideTerraformValue"',
    'AWS_ACCESS_KEY_ID=insideAccessKey',
    'AWS_SECRET_ACCESS_KEY=insideSecretKey',
    'Authorization: Bearer insideBearer',
  ]) assert.doesNotMatch(inspectLine(line).raw, /inside/);
});

test("Учётные данные URL и Cookie скрыты до отправки", () => {
  for (const line of [
    'https://admin:FakePassword123@example.com',
    'postgres://admin:FakePassword123@localhost:5432/db',
    'Cookie: session=FakeSession123',
  ]) assert.doesNotMatch(inspectLine(line).raw, /FakePassword123|FakeSession123/);
});

test("SEC-01: семь строк приложенного test-secrets.log", () => {
  const rows = [
    ['password=TestPassword123', 'TestPassword123'],
    ['token=TestToken123456', 'TestToken123456'],
    ['Authorization: Bearer FakeToken123456', 'FakeToken123456'],
    ['api_key=FakeApiKey123456', 'FakeApiKey123456'],
    ['https://admin:FakePassword123@example.com', 'FakePassword123'],
    ['Cookie: session=FakeSession123', 'FakeSession123'],
    ['postgres://admin:FakePassword123@localhost:5432/db', 'FakePassword123'],
  ];
  for (const [line, secret] of rows) assert.doesNotMatch(inspectLine(line).raw, new RegExp(secret));
});

test("Весь заголовок Cookie и Set-Cookie скрыт, включая вторую пару", () => {
  for (const header of ["Cookie", "Set-Cookie"]) {
    const result = inspectLine(header + ": sid=FAKE_A; csrf=FAKE_B");
    assert.doesNotMatch(result.raw, /FAKE_/);
    assert.match(result.raw, /REDACTED/);
  }
});
test("Вложенный JSON сохраняет адрес ресурса и скрывает значения", () => {
  const data = {addr:"vm.prod", rows:[{token:"FAKE_A"}, {sensitive:true,value:["FAKE_B"]},
    {url:"https://demo:FAKE_C@host"}, {notes:"TF_VAR_password=FAKE_D"}]};
  const result = inspectLine(JSON.stringify(data));
  assert.doesNotMatch(result.raw, /FAKE_/);
  assert.equal(JSON.parse(result.raw).addr,"vm.prod");
});
