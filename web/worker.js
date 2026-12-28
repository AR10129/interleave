// Runs the Go engine away from the page, so a long search never freezes it.
importScripts("wasm_exec.js");

self.interleaveReady = () => postMessage({ programs: JSON.parse(self.interleavePrograms()) });

onmessage = ({ data }) => {
  try {
    postMessage({ ...data, result: JSON.parse(self.interleaveRun(data.id, data.fixed)) });
  } catch (err) {
    postMessage({ error: String(err) });
  }
};

(async () => {
  const go = new Go();
  const response = await fetch("main.wasm");
  if (!response.ok) throw new Error(`main.wasm: ${response.status}`);
  // Not instantiateStreaming, which fails on hosts that send the wrong type.
  const { instance } = await WebAssembly.instantiate(await response.arrayBuffer(), go.importObject);
  await go.run(instance);
})().catch((err) => postMessage({ error: String(err) }));
