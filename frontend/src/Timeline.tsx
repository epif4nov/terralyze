import { useEffect, useRef, useState } from "react";
import { init, use } from "echarts/core";
import { BarChart } from "echarts/charts";
import { GridComponent } from "echarts/components";
import { CanvasRenderer } from "echarts/renderers";
import type { Operation } from "./log";

use([BarChart, GridComponent, CanvasRenderer]);
const pageSize = 12;
export function Timeline({
  operations,
  jump,
}: {
  operations: Operation[];
  jump: (id: string) => void;
}) {
  const host = useRef<HTMLDivElement>(null);
  const [page, setPage] = useState(0);
  const jumpRef = useRef(jump);
  jumpRef.current = jump;
  const rows = operations.slice(page * pageSize, (page + 1) * pageSize);
  useEffect(() => {
    if (!host.current || !operations.length) return;
    const visible = operations.slice(page * pageSize, (page + 1) * pageSize);
    const valid = visible.filter(
      (op) => op.duration_ms !== null && op.start && op.end,
    );
    if (!valid.length) return;
    const origin = Math.min(...valid.map((op) => Date.parse(op.start!)));
    const chart = init(host.current);
    chart.setOption({
      grid: { top: 16, right: 24, bottom: 38, left: 85 },
      xAxis: {
        type: "value",
        name: "с",
        min: 0,
        splitLine: { lineStyle: { color: "#e5ecf2" } },
      },
      yAxis: {
        type: "category",
        inverse: true,
        data: valid.map((op) => "Стр. " + op.event_ids[0]),
      },
      series: [
        {
          type: "bar",
          stack: "time",
          silent: true,
          itemStyle: { color: "transparent" },
          data: valid.map((op) => (Date.parse(op.start!) - origin) / 1000),
        },
        {
          type: "bar",
          stack: "time",
          barMaxWidth: 17,
          data: valid.map((op) => ({
            value: op.duration_ms! / 1000,
            itemStyle: {
              color: op.status === "error" ? "#be435c" : "#167b70",
              borderRadius: 3,
            },
          })),
        },
      ],
    });
    chart.on("click", (params) => {
      if (params.seriesIndex === 1)
        jumpRef.current(valid[params.dataIndex].event_ids[0]);
    });
    const resize = new ResizeObserver(() => chart.resize());
    resize.observe(host.current);
    return () => {
      resize.disconnect();
      chart.dispose();
    };
  }, [operations, page]);
  return (
    <section id="operations">
      <h2>Последовательность операций</h2>
      {!rows.length && <p>В логе нет распознанных операций.</p>}
      {rows.some((op) => op.duration_ms !== null) && (
        <>
          <p>Секунды от первого начала на этой странице</p>
          <div
            ref={host}
            style={{
              height:
                64 + 28 * rows.filter((op) => op.duration_ms !== null).length,
            }}
          />
        </>
      )}
      {rows.map((op) => (
        <div className="operation" key={op.operation_id}>
          <div>
            <strong>{op.resource}</strong> · {op.action}
            <small>
              {
                {
                  running: "Начата",
                  success: "Завершена",
                  error: "Ошибка",
                  unknown: "Статус неизвестен",
                }[op.status]
              }{" "}
              ·{" "}
              {op.duration_ms === null
                ? "Длительность: нет данных"
                : op.duration_ms + " мс"}
            </small>
          </div>
          <div>
            {op.event_ids.map((id) => (
              <button key={id} onClick={() => jump(id)}>
                Стр. {id}
              </button>
            ))}
          </div>
        </div>
      ))}
      {operations.length > pageSize && (
        <nav>
          <button disabled={!page} onClick={() => setPage(page - 1)}>
            Назад
          </button>
          {page + 1} / {Math.ceil(operations.length / pageSize)}
          <button
            disabled={(page + 1) * pageSize >= operations.length}
            onClick={() => setPage(page + 1)}
          >
            Далее
          </button>
        </nav>
      )}
    </section>
  );
}
