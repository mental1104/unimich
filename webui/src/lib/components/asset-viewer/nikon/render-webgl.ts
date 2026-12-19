import { EDGE } from './render-look.ts';

const vertex = `#version 300 es
void main() {
  vec2 p = vec2(gl_VertexID == 1 ? 3.0 : -1.0, gl_VertexID == 2 ? 3.0 : -1.0);
  gl_Position = vec4(p, 0.0, 1.0);
}`;

const fragment = `#version 300 es
precision highp float;
precision highp sampler3D;
uniform sampler2D photo;
uniform sampler2D gain;
uniform sampler3D cube;
uniform float strength;
out vec4 color;
void main() {
  ivec2 xy = ivec2(gl_FragCoord.xy);
  xy.y = textureSize(photo, 0).y - 1 - xy.y;
  vec4 inputPixel = texelFetch(photo, xy, 0);
  ivec3 rgb = ivec3(inputPixel.rgb * 255.0 + 0.5);
  vec3 base = vec3(texelFetch(gain, ivec2(rgb.r, 0), 0).r,
                   texelFetch(gain, ivec2(rgb.g, 0), 0).g,
                   texelFetch(gain, ivec2(rgb.b, 0), 0).b);
  float edge = float(textureSize(cube, 0).x);
  vec3 graded = texture(cube, (base * (edge - 1.0) + 0.5) / edge).rgb;
  color = vec4(mix(base, graded, strength), inputPixel.a);
}`;

function shader(gl: WebGL2RenderingContext, type: number, code: string) {
  const result = gl.createShader(type);
  if (!result) {
    throw new Error('Shader allocation failed');
  }
  gl.shaderSource(result, code);
  gl.compileShader(result);
  return result;
}

// 独立的 WebGL 画布允许着色器不可用或上下文丢失后，继续在目标画布上使用 Canvas 2D。
export function createGpu(image: ImageData) {
  const canvas = document.createElement('canvas');
  canvas.width = image.width;
  canvas.height = image.height;
  const gl = canvas.getContext('webgl2', { antialias: false, depth: false, premultipliedAlpha: false });
  if (!gl) {
    return;
  }
  const dispose = () => {
    gl.getExtension('WEBGL_lose_context')?.loseContext();
    canvas.width = canvas.height = 0;
  };
  try {
    const program = gl.createProgram();
    if (!program || gl.drawingBufferWidth !== image.width || gl.drawingBufferHeight !== image.height) {
      throw new Error('WebGL allocation failed');
    }
    gl.attachShader(program, shader(gl, gl.VERTEX_SHADER, vertex));
    gl.attachShader(program, shader(gl, gl.FRAGMENT_SHADER, fragment));
    gl.linkProgram(program);
    if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
      throw new Error('WebGL program failed');
    }
    gl.useProgram(program);
    gl.disable(gl.DITHER);
    const strength = gl.getUniformLocation(program, 'strength');
    for (const [unit, name] of ['photo', 'gain', 'cube'].entries()) {
      const target = name === 'cube' ? gl.TEXTURE_3D : gl.TEXTURE_2D;
      gl.activeTexture(gl.TEXTURE0 + unit);
      gl.bindTexture(target, gl.createTexture());
      gl.texParameteri(target, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
      gl.texParameteri(target, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
      gl.uniform1i(gl.getUniformLocation(program, name), unit);
    }
    gl.activeTexture(gl.TEXTURE0);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, image.width, image.height, 0, gl.RGBA, gl.UNSIGNED_BYTE, image.data);
    gl.activeTexture(gl.TEXTURE1);
    gl.texStorage2D(gl.TEXTURE_2D, 1, gl.RGBA8, 256, 1);
    gl.activeTexture(gl.TEXTURE2);
    gl.texStorage3D(gl.TEXTURE_3D, 1, gl.RGBA8, EDGE, EDGE, EDGE);
    let installed: Uint8Array | undefined;
    return {
      dispose,
      draw(target: CanvasRenderingContext2D, gain: Uint8Array, cube: Uint8Array, amount: number) {
        if (installed !== cube) {
          gl.activeTexture(gl.TEXTURE2);
          gl.texSubImage3D(gl.TEXTURE_3D, 0, 0, 0, 0, EDGE, EDGE, EDGE, gl.RGBA, gl.UNSIGNED_BYTE, cube);
          installed = cube;
        }
        gl.activeTexture(gl.TEXTURE1);
        gl.texSubImage2D(gl.TEXTURE_2D, 0, 0, 0, 256, 1, gl.RGBA, gl.UNSIGNED_BYTE, gain);
        gl.uniform1f(strength, amount);
        gl.drawArrays(gl.TRIANGLES, 0, 3);
        if (gl.isContextLost() || gl.getError() !== gl.NO_ERROR) {
          throw new Error('WebGL draw failed');
        }
        target.drawImage(canvas, 0, 0);
      },
    };
  } catch {
    dispose();
    return;
  }
}
