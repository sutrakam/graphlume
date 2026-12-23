#include <cuda_runtime.h>
#include "common.h"

struct Vec3 {
    float x, y, z;
};

__device__ float dot(const Vec3 &a, const Vec3 &b) {
    return a.x * b.x + a.y * b.y + a.z * b.z;
}

__global__ void lengths(const Vec3 *in, float *out, int n) {
    int i = blockIdx.x * blockDim.x + threadIdx.x;
    if (i < n) {
        out[i] = dot(in[i], in[i]);
    }
}

void launch(const Vec3 *in, float *out, int n) {
    lengths<<<(n + 255) / 256, 256>>>(in, out, n);
}
