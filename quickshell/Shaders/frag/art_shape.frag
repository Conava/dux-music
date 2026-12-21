#version 450

// A circle morphing into a rounded square, so the cover can change shape in flight without a second texture.

layout(location = 0) in vec2 qt_TexCoord0;
layout(location = 0) out vec4 fragColor;

layout(std140, binding = 0) uniform buf {
    mat4 qt_Matrix;
    float qt_Opacity;
    float morph;
    float sizePx;
    float cornerRadius; // as a fraction of the side
} ubuf;

layout(binding = 1) uniform sampler2D source;

float sdRoundBox(vec2 p, float halfSide, float r) {
    vec2 q = abs(p) - vec2(halfSide - r);
    return length(max(q, 0.0)) + min(max(q.x, q.y), 0.0) - r;
}

void main() {
    vec2 p = qt_TexCoord0 - 0.5;
    float circle = length(p) - 0.5;
    float shape = sdRoundBox(p, 0.5, clamp(ubuf.cornerRadius, 0.0, 0.5));
    float mask = clamp(0.5 - mix(circle, shape, ubuf.morph) * ubuf.sizePx, 0.0, 1.0);
    fragColor = texture(source, qt_TexCoord0) * mask * ubuf.qt_Opacity;
}
