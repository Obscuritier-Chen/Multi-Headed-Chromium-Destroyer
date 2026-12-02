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
