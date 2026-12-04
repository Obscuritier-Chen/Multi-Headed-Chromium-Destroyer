/* tslint:disable */
/* eslint-disable */

export class CmaEsState {
    free(): void;
    [Symbol.dispose](): void;
    ask(): Float64Array;
    export_best_indv(): Float64Array;
    export_covar(): Float64Array;
    export_mean(): Float64Array;
    inject(outer_vec: Float64Array, fitness: number): void;
    constructor(dim: number, sigma: number, m: Float64Array, seed: number, mig_k: number);
    tell(fitnesses: Float64Array): void;
}

export type InitInput = RequestInfo | URL | Response | BufferSource | WebAssembly.Module;

export interface InitOutput {
    readonly memory: WebAssembly.Memory;
    readonly __wbg_cmaesstate_free: (a: number, b: number) => void;
    readonly cmaesstate_ask: (a: number) => [number, number];
    readonly cmaesstate_export_best_indv: (a: number) => [number, number];
    readonly cmaesstate_export_covar: (a: number) => [number, number];
    readonly cmaesstate_export_mean: (a: number) => [number, number];
    readonly cmaesstate_inject: (a: number, b: number, c: number, d: number) => void;
    readonly cmaesstate_new: (a: number, b: number, c: number, d: number, e: number, f: number) => number;
    readonly cmaesstate_tell: (a: number, b: number, c: number) => void;
    readonly __wbindgen_externrefs: WebAssembly.Table;
    readonly __wbindgen_free: (a: number, b: number, c: number) => void;
    readonly __wbindgen_malloc: (a: number, b: number) => number;
    readonly __wbindgen_start: () => void;
}

export type SyncInitInput = BufferSource | WebAssembly.Module;

/**
 * Instantiates the given `module`, which can either be bytes or
 * a precompiled `WebAssembly.Module`.
 *
 * @param {{ module: SyncInitInput }} module - Passing `SyncInitInput` directly is deprecated.
 *
 * @returns {InitOutput}
 */
export function initSync(module: { module: SyncInitInput } | SyncInitInput): InitOutput;

/**
 * If `module_or_path` is {RequestInfo} or {URL}, makes a request and
 * for everything else, calls `WebAssembly.instantiate` directly.
 *
 * @param {{ module_or_path: InitInput | Promise<InitInput> }} module_or_path - Passing `InitInput` directly is deprecated.
 *
 * @returns {Promise<InitOutput>}
 */
export default function __wbg_init (module_or_path?: { module_or_path: InitInput | Promise<InitInput> } | InitInput | Promise<InitInput>): Promise<InitOutput>;
