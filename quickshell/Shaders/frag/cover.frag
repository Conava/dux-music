#version 450

// A cover cropped to fill a square with a radius per corner, sampled from the Image itself. Quickshell's
// ClippingRectangle draws through a hidden mask layer, which can stay empty for good in a pooled list row once the
// window was closed.

layout(location = 0) in vec2 qt_TexCoord0;
layout(location = 0) out vec4 fragColor;

layout(std140, binding = 0) uniform buf {
    mat4 qt_Matrix;
    float qt_Opacity;
    float zoom;
    vec2 size;
    vec2 pictureSize;
    vec4 radii; // top left, top right, bottom left, bottom right, in pixels of the item
} ubuf;

layout(binding = 1) uniform sampler2D source;

void main() {
    vec2 halfSize = ubuf.size * 0.5;
    vec2 p = qt_TexCoord0 * ubuf.size - halfSize;
    vec2 side = p.y < 0.0 ? ubuf.radii.xy : ubuf.radii.zw;
    float r = min(p.x < 0.0 ? side.x : side.y, min(halfSize.x, halfSize.y));
    vec2 q = abs(p) - halfSize + r;
    float edge = length(max(q, 0.0)) - r;
    float smoothed = clamp(0.5 - edge / max(fwidth(edge), 0.0001), 0.0, 1.0);
    // only the rounded part is smoothed: a straight side stays hard, so covers side by side show no line between them
    float mask = q.x > 0.0 && q.y > 0.0 ? smoothed : 1.0;

    vec2 picture = max(ubuf.pictureSize, vec2(1.0));
    vec2 drawn = picture * max(ubuf.size.x / picture.x, ubuf.size.y / picture.y) * ubuf.zoom;
    vec2 uv = (qt_TexCoord0 - 0.5) * ubuf.size / max(drawn, vec2(0.0001)) + 0.5;
    fragColor = texture(source, uv) * mask * ubuf.qt_Opacity;
}
