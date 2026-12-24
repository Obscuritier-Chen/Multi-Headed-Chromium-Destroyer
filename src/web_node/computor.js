import init, { CmaEsState } from '/src/computing/evo_rs.js';

const wasmReady = init();

let webPort = null;
let evalPort = null;

// 当前训练（同一时间最多一个）。断连或收到新任务时被停止并替换。
// { session, stopped, cma, dim }
let run = null;

// 评估端最近一次就绪所对应的连接编号，以及等待就绪的训练
let evalReadySession = 0;
let readyWaiters = [];          // [{ session, resolve }]

// 尚未返回的评估请求：id → resolve。用 id 匹配结果，旧训练的迟到结果会被忽略
const pendingEvals = new Map();
let nextEvalId = 0;

onmessage = e =>{
    webPort = e.ports[0];
    evalPort = e.ports[1];

    // 评估端口只挂一个常驻监听器，ready 和 result 都在这里分发
    evalPort.onmessage = onEvalMessage;

    webPort.onmessage = m =>{
        const data = m.data;

        if(data.type === 'initialise') {
            startRun(data);
        }

        else if(data.type === 'injection') {
            if(run !== null && run.cma !== null && data.session === run.session) {
                inject(run, data.outer);
            }
        }

        else if(data.type === 'reset') {
            if(run !== null && run.session === data.session) stopRun();
        }
    };
};

function onEvalMessage(e)
{
    const data = e.data;

    if(data.type === 'ready') {
        evalReadySession = data.session;
        readyWaiters = readyWaiters.filter(w => {
            if(w.session !== data.session) return true;
            w.resolve(true);
            return false;
        });
    }

    else if(data.type === 'result') {
        const resolve = pendingEvals.get(data.id);
        if(resolve === undefined) return;   // 已被 stopRun 作废的请求
        pendingEvals.delete(data.id);
        resolve(data.fitnesses);
    }
}

function startRun(data)
{
    stopRun();

    const r = { session: data.session, stopped: false, cma: null, dim: 0 };
    run = r;

    trainLoop(r, data.cmaInitialArgs, data.cmaTrainingParams)
        .catch(err => { if(!r.stopped) fatal(err); })
        .finally(() => {
            if(r.cma !== null) r.cma.free();   // 释放 wasm 内存
            r.cma = null;
            if(run === r) run = null;
        });
}

// 停止当前训练：唤醒所有挂起的等待，训练循环醒来后发现 stopped 即退出
function stopRun()
{
    if(run === null) return;

    run.stopped = true;
    run = null;

    for(const resolve of pendingEvals.values()) resolve(null);
    pendingEvals.clear();

    for(const w of readyWaiters) w.resolve(false);
    readyWaiters = [];
}

// 等待评估端发来本次连接的 {type: 'ready'}，之后才能发送评估请求
function waitForEvaluatorReady(session)
{
    if(evalReadySession === session) return Promise.resolve(true);
    return new Promise(resolve => readyWaiters.push({ session, resolve }));
}

function requestEval(flat, lambda)
{
    const id = ++nextEvalId;
    return new Promise(resolve => {
        pendingEvals.set(id, resolve);
        evalPort.postMessage({
            type: 'evaluation',
            id,
            evalCoreParams: { flat, lambda },
        });
    });
}

const CMA_PARAMS = [
  { name: 'dim',    check: isUint },
  { name: 'sigma',  check: isNum },
  { name: 'm',      check: isF64 },   // Float64Array，长度必须等于 dim
  { name: 'seed',   check: isUint },
  { name: 'migK',   check: isUint },
];

function createCma(cmaInitialArgs)
{
    const known = new Set(CMA_PARAMS.map(p => p.name));
    for(const key of Object.keys(cmaInitialArgs)) {
        if(!known.has(key)) throw new Error(`unknown field: ${key}`);
    }

    const args = CMA_PARAMS.map(({name, check}) => {
        if(! (name in cmaInitialArgs)) throw new Error(`missing field: ${name}`);
        if(!check(cmaInitialArgs[name])) throw new Error(`missmatched type in field:${name}`);

        return cmaInitialArgs[name];
    });

    if(cmaInitialArgs.m.length !== cmaInitialArgs.dim) throw new Error(`missmatched dim between m and dim`);

    return new CmaEsState(...args);
}

function checkTrainingParams(cmaTrainingParams)
{
    if(! ('maxGen' in cmaTrainingParams)) throw new Error(`missing param: maxGen`);
    if(! ('tMig' in cmaTrainingParams)) throw new Error(`missing param: tMig`);

    if(!isUint(cmaTrainingParams.maxGen)) throw new Error('missmatched type in param: maxGen');
    if(!isUint(cmaTrainingParams.tMig)) throw new Error('missmatched type in param: tMig');

    return { maxGen: cmaTrainingParams.maxGen, tMig: cmaTrainingParams.tMig };
}

async function trainLoop(r, cmaInitialArgs, cmaTrainingParams)
{
    const { maxGen, tMig } = checkTrainingParams(cmaTrainingParams);

    await wasmReady;
    if(r.stopped) return;

    r.cma = createCma(cmaInitialArgs);
    r.dim = cmaInitialArgs.dim;

    // 在评估端 ready 之前不开始训练
    if(!await waitForEvaluatorReady(r.session)) return;

    let bestVec = null;
    let bestFit = Infinity;

    for(let g=1; g<=maxGen; g++)
    {
        const flat = r.cma.ask();
        const lambda = flat.length / r.dim;

        const fitnesses = await requestEval(flat, lambda);
        if(r.stopped) return;

        // 适应度数量不对时直接报错，避免 tell 里出现错位
        if(!isF64(fitnesses) || fitnesses.length !== lambda) {
            throw new Error(`invalid fitnesses from evaluator: expected Float64Array(${lambda})`);
        }

        for(let i=0; i<lambda; i++) {
            if(fitnesses[i] < bestFit) {
                bestFit = fitnesses[i];
                bestVec = flat.slice(i * r.dim, (i + 1) * r.dim);
            }
        }

        r.cma.tell(fitnesses);

        if(g % tMig == 0)
        {
            const best = r.cma.export_best_indv();

            webPort.postMessage({
                type: 'migration',
                session: r.session,
                data: {vec: best.slice(0, r.dim), fitness: best[r.dim]},
            });
        }
    }

    if(bestVec === null) throw new Error('no finite fitness during training');

    const mean = r.cma.export_mean();
    const covar = r.cma.export_covar();

    webPort.postMessage({
        type: 'end',
        session: r.session,
        data: {mean, covar, best: {vec: bestVec, fitness: bestFit}},
    });
}

function inject(r, outer)
{
    // 外部迁移个体不可信：任何不合法的输入都直接丢弃，不抛异常
    if(outer === null || typeof outer !== 'object') return;

    if(! ('vec' in outer)) return;
    if(! ('fitness' in outer)) return;

    if(!isF64(outer.vec) || outer.vec.length !== r.dim) return;   // 长度不符会让 wasm 内部 panic
    if(!isNum(outer.fitness)) return;

    r.cma.inject(outer.vec, outer.fitness);
}


// 致命错误：以"未捕获异常"的方式上报，使浏览器 Worker 触发 error 事件（主线程 worker.onerror 可收到），
// Node 的 worker_threads 中则等同于未捕获异常使线程退出。
// reportError 不会中断当前执行，因此用它代替直接 throw（那样会落在 Promise 拒绝里）。
const fatal = typeof reportError === 'function'
    ? err => reportError(err)
    : err => setTimeout(() => { throw err; }, 0);

function isUint(v) { return Number.isInteger(v) && v >= 0; }
function isNum(v)  { return Number.isFinite(v); }
function isF64(v)  { return v instanceof Float64Array; }
