import { prepare } from "./log";
self.onmessage = async ({ data }: MessageEvent<File>) => {
  try {
    self.postMessage({ result: await prepare(data) });
  } catch (error) {
    self.postMessage({
      error:
        error instanceof TypeError
          ? "Требуется текстовый файл UTF-8."
          : String((error as Error).message),
    });
  }
};
