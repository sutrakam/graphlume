#version 450
#include "lighting.glsl"

struct Light {
    vec3 position;
    vec3 color;
};

uniform Light light;
in vec3 normal;
out vec4 fragColor;

float lambert(vec3 n, vec3 l) {
    return max(dot(n, l), 0.0);
}

void main() {
    float k = lambert(normalize(normal), normalize(light.position));
    fragColor = vec4(light.color * k, 1.0);
}
