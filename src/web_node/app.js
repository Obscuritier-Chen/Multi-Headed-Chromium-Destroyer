const webWorker = new Worker('/src/web_node/communicator.js', { type: 'module' });
const calWorker = new Worker('/src/web_node/computor.js', { type: 'module' });
const evalWorker = new Worker('/src/web_node/evaluator.js');

for (const [name, worker] of [
    ['communicator', webWorker],
    ['computor', calWorker],
    ['evaluator', evalWorker],
]) {
    worker.onerror = (e) => {
        console.error(`[${name} worker error]`, e.message, `${e.filename}:${e.lineno}:${e.colno}`, e.error);
    };
    worker.onmessageerror = (e) => {
        console.error(`[${name} worker messageerror]`, e);
    };
}

const wcChannel = new MessageChannel();
const weChannel = new MessageChannel();
const ceChannel = new MessageChannel();

webWorker.postMessage(
    { wsUrl: 'ws://localhost:8080/ws', wsOptionalParams: {} },
    [wcChannel.port1, weChannel.port1]
);
calWorker.postMessage(null, [wcChannel.port2, ceChannel.port1]);
evalWorker.postMessage(null, [weChannel.port2, ceChannel.port2]);
