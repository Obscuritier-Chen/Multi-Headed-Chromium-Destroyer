let fit = null;

// 最近一次收到的初始化所属的连接编号。断连重连后会收到新的 eval_init，
// 旧的初始化若还在加载 wasm，加载完成后发现编号过期就放弃。
let latestSession = 0;


let webPort = null;
let calPort = null;

onmessage = e => {
    webPort = e.ports[0];
    calPort = e.ports[1];

    webPort.onmessage = m => {
        const data  = m.data;

        if(data.type === 'initialise') {
            initialise(data).catch(fatal);
        }
    }

    calPort.onmessage = m => {
        const data = m.data;

        if(data.type === 'evaluation') {
            if(fit === null) throw new Error('evaluation received before evaluator is ready');

            evalue(data.id, data.evalCoreParams);
        }
    }
}

async function initialise(data) {
    const session = data.session;
    latestSession = session;

    const exports = await load(data.evalCoreParams);
    if(session !== latestSession) return;   // 加载期间又来了新的初始化

    // 以下同步执行，期间不会处理评估请求，不会用到未初始化的模块
    fit = exports;
    init(data.targetParams);

    // 就绪握手：只有 wasm 加载和目标图设置都成功后，才通知计算端可以发送评估请求
    calPort.postMessage({type: 'ready', session});
}

async function load(evalCoreParams) {
    if(! ('url' in evalCoreParams)) throw new Error('missing field: url');
    const url = evalCoreParams.url;

    const {instance} = await WebAssembly.instantiateStreaming(
        fetch(url),
        {}
    );

    return instance.exports;
}

function init(targetParams) {
    if(! ('graph' in targetParams)) throw new Error('missing field: graph');
    const {K, W, H} = targetParams.graph;

    const dim = fit.tri_init(K, W, H);

    // ---- 合成目标图（RGBA8）：蓝底 + 红圆 + 绿方块 ------------------------------
    const target = new Uint8Array(W * H * 4);
    for (let y = 0; y < H; y++) {
        for (let x = 0; x < W; x++) {
            const i = (y * W + x) * 4;
            const inCircle = (x - 40) ** 2 + (y - 24) ** 2 < 14 ** 2;
            const inSquare = x >= 8 && x < 30 && y >= 34 && y < 56;
            let r = 30, g = 60, b = 120;
            if (inCircle) { r = 220; g = 40; b = 40; }
            if (inSquare) { r = 40; g = 200; b = 80; }
            target[i] = r; target[i + 1] = g; target[i + 2] = b; target[i + 3] = 255;
        }
    }
    withBuffer(target.length, p => {
        new Uint8Array(fit.memory.buffer, p, target.length).set(target);
        if (fit.tri_set_target(p) !== 0) throw new Error('tri_set_target failed');
    });

    const zero = new Float64Array(dim).fill(0.5);
    for (let t = 0; t < K; t++) zero[t * 10 + 9] = 0;
    const f0 = evalBatch(zero, 1)[0];
    let s = 0;
    for (let i = 0; i < W * H; i++)
        for (let c = 0; c < 3; c++) {
            const d = 1 - target[i * 4 + c] / 255;
            s += d * d;
        }
    const expected = s / (W * H * 3);
    console.log(`sanity: 透明个体 f = ${f0.toExponential(4)}, 期望 ${expected.toExponential(4)}`);
    if (Math.abs(f0 - expected) > 1e-6) throw new Error('integrity check failed');
}

// 把 JS 数组拷入评估模块的内存：先 alloc，写入，再使用
function withBuffer(bytes, fn) {
    const p = fit.alloc(bytes);
    try { return fn(p); } finally { fit.dealloc(p, bytes); }
}

// ---- 批量评估：flat 为 lambda*n 个 f64，返回 lambda 个适应度 -----------------
function evalBatch(flat, lambda) {
    const xBytes = flat.length * 8;
    const oBytes = lambda * 8;
    const xPtr = fit.alloc(xBytes);
    const oPtr = fit.alloc(oBytes);
    try {
        // 注意：alloc 可能让内存增长，所以在 alloc 之后再创建视图
        new Float64Array(fit.memory.buffer, xPtr, flat.length).set(flat);
        const rc = fit.tri_eval_batch(xPtr, lambda, oPtr);
        if (rc !== 0) throw new Error(`tri_eval_batch 返回 ${rc}`);
        return new Float64Array(fit.memory.buffer, oPtr, lambda).slice();
    } finally {
        fit.dealloc(xPtr, xBytes);
        fit.dealloc(oPtr, oBytes);
    }
}

// 致命错误上报：浏览器用 reportError（触发 Worker 的 error 事件），Node 中等同于未捕获异常
const fatal = typeof reportError === 'function'
    ? err => reportError(err)
    : err => setTimeout(() => { throw err; }, 0);

function evalue(id, evalParams) {
    if(! ('flat' in evalParams)) throw new Error('missing field: flat');
    if(! ('lambda' in evalParams)) throw new Error('missing field: lambda');

    calPort.postMessage({type: 'result', id, fitnesses: evalBatch(evalParams.flat, evalParams.lambda)})
}