// 用 Node 验证 wasm 版 CMA-ES 的 ask/tell 循环（sphere 函数）
// 运行：node js-test/sphere.cjs   （需先执行 wasm-pack build --target nodejs）
const { CmaEsState } = require('../../src/evo-rs/pkg/evo_rs.js');

const dim = 10;
const maxGen = 300;

const cma = new CmaEsState(
    dim,                              // dim
    1.0,                              // sigma
    new Float64Array(dim).fill(3.0),  // 初始均值
    42,                               // seed（u32）
    1,                                // mig_k
);

function sphere(x) {
    let s = 0;
    for (let i = 0; i < x.length; i++) s += x[i] * x[i];
    return s;
}

for (let g = 1; g <= maxGen; g++) {
    // ask：返回扁平数组，长度 n·λ，按个体连续排列
    const flat = cma.ask();
    const lambda = flat.length / dim;

    // 在 JS 中评估
    const fitness = new Float64Array(lambda);
    for (let i = 0; i < lambda; i++) {
        fitness[i] = sphere(flat.subarray(i * dim, (i + 1) * dim));
    }

    // tell：传回适应度（顺序与 ask 一致）
    cma.tell(fitness);

    if (g % 50 === 0) {
        // export_best_indv 返回 [x_0 … x_{n-1}, f]
        const best = cma.export_best_indv();
        const f = best[best.length - 1];
        console.log(`gen ${String(g).padStart(4)}  best f = ${f.toExponential(3)}`);
    }
}

const final = cma.export_best_indv();
console.log('final best f =', final[final.length - 1]);
console.log('final mean  =', Array.from(cma.export_mean()).map(v => v.toFixed(4)).join(' '));
