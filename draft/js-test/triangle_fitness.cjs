// 联调测试：wasm 版 CMA-ES（pkg/evo_rs.js） + 独立评估模块（triangle-fitness）
// 流程：CMA ask → 把种群拷入评估模块内存 → tri_eval_batch → CMA tell
// 运行前需要：
//   1. wasm-pack build --target nodejs          （生成 pkg/）
//   2. cd triangle-fitness; cargo build --release --target wasm32-unknown-unknown
// 运行：node js-test/triangle_fitness.cjs

const fs = require('fs');
const path = require('path');
const { CmaEsState } = require('../../src/evo-rs/pkg/evo_rs.js');

const WASM_PATH = path.join(__dirname, '..', '..', 'src', 'triangle-fitness', 'pkg', 'triangle_fitness.wasm');

const K = 20;          // 三角形数
const W = 64, H = 64;  // 目标图尺寸
const MAX_GEN = 150;

// ---- 加载评估模块（纯 C ABI，无 imports） -----------------------------------
const fitMod = new WebAssembly.Module(fs.readFileSync(WASM_PATH));
const fit = new WebAssembly.Instance(fitMod, {}).exports;

const dim = fit.tri_init(K, W, H);
if (dim !== 10 * K) throw new Error(`tri_init 返回维度 ${dim}，期望 ${10 * K}`);

// 把 JS 数组拷入评估模块的内存：先 alloc，写入，再使用
function withBuffer(bytes, fn) {
    const p = fit.alloc(bytes);
    try { return fn(p); } finally { fit.dealloc(p, bytes); }
}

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
    if (fit.tri_set_target(p) !== 0) throw new Error('tri_set_target 失败');
});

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

// ---- 健全性检查 -----------------------------------------------------------
{
    // 全部透明 → 画布为白，与蓝绿红目标的误差应等于目标与白色的 MSE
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
    if (Math.abs(f0 - expected) > 1e-6) throw new Error('健全性检查失败');
}

// ---- CMA-ES 主循环 ---------------------------------------------------------
const cma = new CmaEsState(
    dim,                                // dim = 10K
    0.3,                                // sigma
    new Float64Array(dim).fill(0.5),    // 初始均值：所有分量取 [0,1] 中点
    42,                                 // seed
    1,                                  // mig_k
);

const t0 = Date.now();
for (let g = 1; g <= MAX_GEN; g++) {
    const flat = cma.ask();
    const lambda = flat.length / dim;
    const fitness = evalBatch(flat, lambda);
    cma.tell(fitness);

    if (g % 25 === 0) {
        const best = cma.export_best_indv();
        console.log(`gen ${String(g).padStart(4)}  best f = ${best[best.length - 1].toExponential(4)}`);
    }
}
console.log(`用时 ${((Date.now() - t0) / 1000).toFixed(2)} s`);
