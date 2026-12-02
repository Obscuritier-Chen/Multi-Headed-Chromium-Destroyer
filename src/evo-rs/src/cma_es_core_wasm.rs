use nalgebra::{DMatrix, DVector, SymmetricEigen};
use rand::{rngs::StdRng, SeedableRng};
use rand_distr::{Distribution, StandardNormal};

pub struct CmaEsCoreWasm {
    mean_vector: DVector<f64>,
    covar_matrix: DMatrix<f64>,
    sigma: f64,
    dim: usize,
    lambda: usize,

    eigenvecs: DMatrix<f64>,
    eigenvals: DVector<f64>,

    pub populations: Vec<(DVector<f64>, f64)>,

    path_sigma: DVector<f64>,
    path_covar: DVector<f64>,

    top_mu_vec: Vec<DVector<f64>>,
    update_vec: DVector<f64>,

    generation: usize,

    rng: StdRng,
}

impl CmaEsCoreWasm {
    pub fn new(dim: usize, sigma: f64, m: DVector<f64>, seed: u32) -> Self {
        // lambda = floor(4 + 3 * ln(dim))
        let lambda = (4.0 + 3.0 * (dim as f64).ln()).floor()  as usize -1; // adapted for island model

        CmaEsCoreWasm {
            mean_vector: m,
            covar_matrix: DMatrix::<f64>::identity(dim, dim),
            sigma,
            dim,
            lambda,

            eigenvecs: DMatrix::<f64>::identity(dim, dim),
            eigenvals: DVector::<f64>::from_element(dim, 1.0),

            populations: Vec::new(),

            path_sigma: DVector::<f64>::from_element(dim, 0.0),
            path_covar: DVector::<f64>::from_element(dim, 0.0),

            top_mu_vec: Vec::new(),
            update_vec: DVector::<f64>::from_element(dim, 0.0),

            generation: 0,

            rng: StdRng::seed_from_u64(seed as u64),
        }
    }

    pub fn mean(&self) -> Vec<f64> {
        self.mean_vector.as_slice().to_vec()
    }

    pub fn covar(&self) -> Vec<f64> {
        self.covar_matrix.as_slice().to_vec()
    }


    pub fn best_indv(&self) -> Vec<f64> {
        let mut best_indv = self.populations[0].0.as_slice().to_vec();
        best_indv.push(self.populations[0].1);
        best_indv
    }

    pub fn decomposition(&mut self) {
        let eig = SymmetricEigen::new(self.covar_matrix.clone());

        self.eigenvals = eig.eigenvalues;
        self.eigenvecs = eig.eigenvectors;
    }

    pub fn gen_ppls(&mut self) {
        self.generation += 1;

        //self.populations = (0..self.lambda)
        //    .map(|_| (DVector::from_fn(self.dim, |_, _| StandardNormal.sample(&mut rng)), 0.0))
        //    .collect();

        //d_sqrt是对角矩阵 现在使用DMatrix导致其被视为稠密矩阵 进行矩阵乘法开销为n^3
        //let d_sqrt = DMatrix::from_diagonal(&self.eigenvals.map(f64::sqrt));
        //let transform = &self.eigenvecs * d_sqrt;
        let d_sqrt = self.eigenvals.map(f64::sqrt);
        

        self.populations = (0..self.lambda)
                .map(|_| {
                    let z = DVector::from_fn(self.dim, |_, _| StandardNormal.sample(&mut self.rng)); //N(0, I)
                    let y = &self.eigenvecs * z.component_mul(&d_sqrt) * self.sigma;
                    (y + &self.mean_vector, 0.0)
                })
                .collect();
    }

    pub fn populations(&self) ->Vec<f64>
    {
        self.populations.iter().flat_map(|(dvec, _)| dvec.iter().copied()).collect()
    }

    pub fn set_fitness(&mut self, fitnesses: &[f64]) {
        assert_eq!(self.populations.len(), fitnesses.len());

        for (i, &f) in self.populations.iter_mut().zip(fitnesses) {
            i.1 = f;
        }
    }

    /// 将迁入个体裁剪后加入种群（需在 set_fitness 之后调用，再 select）
    pub fn add_migrants(&mut self, migrants: Vec<(DVector<f64>, f64)>) {
        let limit = (self.dim as f64).sqrt() + 2.0;

        for (x_mig, fitness) in migrants {
            let y = (&x_mig - &self.mean_vector) / self.sigma;
            let norm = y.norm();

            let x_clipped = if norm > limit {
                &self.mean_vector + y * (limit / norm) * self.sigma
            } else {
                x_mig
            };

            self.populations.push((x_clipped, fitness));
        }
    }

    pub fn select(&mut self) {
        self.populations.sort_by(|a, b| a.1.total_cmp(&b.1));

        let mu = self.lambda / 2;

        self.top_mu_vec = self.populations.iter().take(mu)
                .map(|(dvec, _)| (dvec - &self.mean_vector) / self.sigma)
                .collect();
    }

    fn cal_weights(&self) -> Vec<f64>
    {
        let mu = self.lambda / 2;

        let raw: Vec<f64> = (1..=mu)
        .map(|i| ((mu as f64) + 0.5).ln() - (i as f64).ln())
        .collect();

        let sum: f64 = raw.iter().sum();
        raw.into_iter().map(|w| w / sum).collect()
    }

    pub fn update_m(&mut self) {
        let weights = self.cal_weights();

        self.update_vec = self.top_mu_vec.iter().enumerate()
                .map(|(i, dvec)| dvec * weights[i])
                .sum();

        self.mean_vector += &self.update_vec * self.sigma;
    }

    fn cal_mu_eff(&self) -> f64
    {
        1.0 / self.cal_weights().iter().map(|val| val.powi(2)).sum::<f64>()
    }

    pub fn c_r1(&self) -> f64 {
        let n = self.dim as f64;
        let mu_eff = self.cal_mu_eff();
        2.0 / ((n + 1.3).powi(2) + mu_eff)
    }

    pub fn c_mu(&self) -> f64 {
        let n = self.dim as f64;
        let mu_eff = self.cal_mu_eff();
        (1.0 - self.c_r1()).min(2.0 * (mu_eff - 2.0 + 1.0 / mu_eff) / ((n + 2.0).powi(2) + mu_eff))
    }

    pub fn update_sigma(&mut self) {
        let n = self.dim as f64;

        let mu_eff = self.cal_mu_eff();
        let c_sigma = (mu_eff + 2.0) / (n + mu_eff + 5.0);

        //问题同gen_ppl
        //let d_sqrt_inverse = DMatrix::from_diagonal(&self.eigenvals.map(|x| 1.0 / x.sqrt()));

        /*self.path_sigma = &self.path_sigma * (1.0 - c_sigma)
                + (c_sigma * (2.0 - c_sigma) * mu_eff).sqrt()
                * &self.eigenvecs * &d_sqrt_inverse * &self.eigenvecs.transpose()
                * &self.update_vec;*/

        let d_sqrt = self.eigenvals.map(f64::sqrt);
        let t = self.eigenvecs.tr_mul(&self.update_vec); //Bᵀ·u
        let inv_sqrt_c_u = &self.eigenvecs * t.component_div(&d_sqrt);

        self.path_sigma = &self.path_sigma * (1.0 - c_sigma)
                + (c_sigma * (2.0 - c_sigma) * mu_eff).sqrt() * &inv_sqrt_c_u;

        let d_sigma = 1.0
            + 2.0 * f64::max(0.0, ((mu_eff - 1.0) / (n + 1.0)).sqrt() - 1.0)
            + c_sigma;

        let chi_n = n.sqrt() * (1.0 - 1.0 / (4.0 * n) + 1.0 / (21.0 * n * n));

        self.sigma *= ((c_sigma / d_sigma) * (self.path_sigma.norm() / chi_n - 1.0)).exp();
    }

    pub fn stall_indic(&self) -> u8 {
        let n = self.dim as f64;
        let mu_eff = self.cal_mu_eff();
        let c_sigma = (mu_eff + 2.0) / (n + mu_eff + 5.0);

        let g1 = (self.generation + 1) as i32; // g+1
        let denom = (1.0 - (1.0 - c_sigma).powi(2 * g1)).sqrt();
        let lhs = self.path_sigma.norm() / denom;

        let chi_n = n.sqrt() * (1.0 - 1.0 / (4.0 * n) + 1.0 / (21.0 * n * n));
        let rhs = (1.4 + 2.0 / (n + 1.0)) * chi_n;

        if lhs < rhs { 1 } else { 0 }
    }

    pub fn update_covar(&mut self) {
        let n = self.dim as f64;

        let mu_eff = self.cal_mu_eff();
        let c_covar = (4.0 + mu_eff / n) / (n + 4.0 + 2.0 * mu_eff / n);
        let h_sigma = self.stall_indic() as f64;

        self.path_covar = (1.0 - c_covar) * &self.path_covar
        + h_sigma * (c_covar * (2.0 - c_covar) * mu_eff).sqrt() * &self.update_vec;

        let c_r1 = self.c_r1();
        let c_mu = self.c_mu();

        let rank1_update = &self.path_covar * self.path_covar.transpose();

        let weights = self.cal_weights();

        // 秩 μ 更新：Σ w_i y_i y_iᵀ = Y·Yᵀ，其中 Y 的第 i 列为 sqrt(w_i)·y_i，用一次矩阵乘法完成
        let mu = self.top_mu_vec.len();
        let y_mat = DMatrix::from_fn(self.dim, mu, |r, c| self.top_mu_vec[c][r] * weights[c].sqrt());
        let rankmu_update: DMatrix<f64> = &y_mat * y_mat.transpose(); // Y · Yᵀ

        let delta = (1.0 - h_sigma) * c_covar * (2.0 - c_covar);

        self.covar_matrix = (1.0 - c_r1 - c_mu + c_r1 * delta) * &self.covar_matrix
                + c_r1 * rank1_update + c_mu * rankmu_update;
    }
}
 