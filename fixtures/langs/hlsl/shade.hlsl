#include "common.hlsli"

struct VSOut {
    float4 pos : SV_POSITION;
    float3 normal : NORMAL;
};

float lambert(float3 n, float3 l) {
    return saturate(dot(n, l));
}

float4 main(VSOut input) : SV_TARGET {
    float k = lambert(normalize(input.normal), float3(0, 1, 0));
    return float4(k, k, k, 1);
}
