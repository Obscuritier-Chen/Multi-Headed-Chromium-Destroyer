use nalgebra::{DMatrix, DVector, SymmetricEigen};

use crate::cma_es_core::{self, CmaEsCore};

pub struct CmaEsState {
    core: CmaEsCore,
    eval_f: fn(&DVector<f64>) -> f64,

    t_mig: u32,
    t_dec: u32,

    max_gen: u32,

    tx: crossbeam_channel::Sender<(DVector<f64>, f64)>,
    rx: crossbeam_channel::Receiver<(DVector<f64>, f64)>,
}

impl CmaEsState {
    pub fn new(dim: usize, sigma: f64, m:DVector<f64>,  eval_f: fn(&DVector<f64>) -> f64, t_mig: u32, max_gen: u32, 
        tx: crossbeam_channel::Sender<(DVector<f64>, f64)>,rx: crossbeam_channel::Receiver<(DVector<f64>, f64)>,) ->Self {
        assert!(t_mig >= 1, "t_mig 必须 >= 1，否则取模 g % t_mig 会 panic");

        let core = CmaEsCore::new(dim, sigma, m);

        // 惰性分解间隔：1 / ((c1 + c_mu) · n · 10) 代，至少为 1
        let t_dec = (1.0 / ((core.c_r1() + core.c_mu()) * dim as f64 * 10.0)).max(1.0) as u32;

        CmaEsState { core, eval_f, t_mig, t_dec, max_gen, tx, rx }
    }

    pub fn send_best_indv(&self) {
        let best_indv = self.core.best_indv();

        let _ = self.tx.send(best_indv);
    }

    pub fn train(&mut self) {
        let mut g_cnt: u32 = 0;

        for g in 1..self.max_gen {
            g_cnt+=1;

            if g_cnt == self.t_dec {
                g_cnt = 0;

                self.core.decomposition();
            }
            
            self.core.gen_ppls();
            self.core.eval(self.eval_f);
            self.core.select(self.rx.try_recv().ok());
            self.core.update_m();
            self.core.update_sigma();
            self.core.update_covar();

            if g%self.t_mig == 0 {
                self.send_best_indv();
            }
        }
    }
}