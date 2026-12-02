use crate::cma_es_core_wasm::CmaEsCoreWasm;

use nalgebra::DVector;
use wasm_bindgen::prelude::*;

/// 迁入缓冲区：超过容量时只保留适应度更好的个体
struct MigrantBuffer {
    items: Vec<(DVector<f64>, f64)>,
    cap: usize,
}

impl MigrantBuffer {
    fn new(cap: usize) -> Self {
        Self { items: Vec::with_capacity(cap), cap }
    }

    fn push(&mut self, m: (DVector<f64>, f64)) {
        if self.items.len() < self.cap {
            self.items.push(m);
            return;
        }

        // 找到适应度最差（最大）的个体，若新个体更好则替换
        let worst = self.items.iter().enumerate()
            .max_by(|a, b| a.1.1.total_cmp(&b.1.1))
            .map(|(i, (_, f))| (i, *f));

        if let Some((idx, f_worst)) = worst {
            if m.1 < f_worst {
                self.items[idx] = m;
            }
        }
    }

    /// 取出全部缓冲内容，按适应度排序后返回前 k 个
    fn take_best(&mut self, k: usize) -> Vec<(DVector<f64>, f64)> {
        let mut v: Vec<_> = self.items.drain(..).collect();
        v.sort_by(|a, b| a.1.total_cmp(&b.1));
        v.truncate(k);
        v
    }
}

#[wasm_bindgen]
pub struct CmaEsState {
    core: crate::cma_es_core_wasm::CmaEsCoreWasm,

    t_dec: u32,
    gen_cnt: u32,

    /// 每代最多接收的迁入个体数
    mig_k: usize,
    migrants: MigrantBuffer,
}

#[wasm_bindgen]
impl CmaEsState {
    #[wasm_bindgen(constructor)]
    pub fn new(dim: usize, sigma: f64, m: Vec<f64>, seed: u32, mig_k: usize) -> Self {
        assert!(mig_k >= 1, "mig_k 必须 >= 1");

        let core = CmaEsCoreWasm::new(dim, sigma, DVector::from_vec(m), seed);

        // 惰性分解间隔：1 / ((c1 + c_mu) · n · 10) 代，至少为 1
        let t_dec = (1.0 / ((core.c_r1() + core.c_mu()) * dim as f64 * 10.0)).max(1.0) as u32;

        CmaEsState {
            core,
            t_dec,
            gen_cnt: 0,
            mig_k,
            migrants: MigrantBuffer::new(2 * mig_k),
        }
    }

    pub fn export_best_indv(&self) -> Vec<f64> {
        self.core.best_indv()
    }

    pub fn export_mean(&self) -> Vec<f64>
    {
        self.core.mean()
    }

    pub fn export_covar(&self) -> Vec<f64>
    {
        self.core.covar()
    }

    //ask tell状态机
    pub fn ask(&mut self) -> Vec<f64> {
        self.gen_cnt+=1;

        if self.gen_cnt == self.t_dec {
            self.gen_cnt = 0;

            self.core.decomposition();
        }
        self.core.gen_ppls();

        self.core.populations()
    }

    pub fn tell(&mut self, fitnesses: &[f64])
    {
        self.core.set_fitness(fitnesses);

        // 迁入个体在 set_fitness 之后并入，避免长度断言失败
        let incoming = self.migrants.take_best(self.mig_k);
        self.core.add_migrants(incoming);

        self.core.select();
        self.core.update_m();
        self.core.update_sigma();
        self.core.update_covar();
    }
    
    pub fn inject(&mut self, outer_vec: Vec<f64>, fitness: f64) {
        self.migrants.push((DVector::from_vec(outer_vec), fitness));
    }
}