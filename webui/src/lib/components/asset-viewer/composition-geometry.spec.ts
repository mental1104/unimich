import type { AssetFaceResponseDto } from '@immich/sdk';
import { t } from 'svelte-i18n';
import { get } from 'svelte/store';
import {
  alignCrop,
  analysisMarkers,
  cameraMarkers,
  compositionFields,
  contrastCenter,
  cutsSubject,
  diagonal,
  exposureSeconds,
  faceMarkers,
  fullFrame,
  guides,
  inFrame,
  minScale,
  nearestGuide,
  panCrop,
  projectPoint,
  sourcePoint,
  type CompositionAnalysis,
} from './composition-geometry.ts';

const frame = { width: 1200, height: 800 };
const eye = {
  x: 0.28,
  y: 0.33,
  kind: 'eye' as const,
  confidence: 0.97,
  box: { x: 0.25, y: 0.31, width: 0.05, height: 0.04 },
};
const analysis: CompositionAnalysis = { ...frame, points: [eye] };
const rotated = { width: 800, height: 1200 };

describe('Composition geometry', () => {
  it('filters invalid camera values and preserves zero compensation', () => {
    expect(exposureSeconds('1/125')).toBe(0.008);
    expect(exposureSeconds('0.008')).toBe(0.008);
    expect(exposureSeconds(' .5 ')).toBe(0.5);
    expect(exposureSeconds('1/0')).toBeUndefined();
    expect(exposureSeconds('0/60')).toBeUndefined();
    expect(exposureSeconds('1/30s')).toBeUndefined();
    expect(
      compositionFields(
        { iso: -100, focalLength: Infinity, fNumber: 0, exposureTime: '?', capture: { compensationEv: 0 } },
        get(t),
        'en',
      ),
    ).toEqual([['photo_review.ev', '0 EV']]);
  });
  it('rejects mismatched previews, bad confidences and invalid points independently', () => {
    expect(analysisMarkers(analysis, rotated)).toEqual([]);
    expect(
      analysisMarkers(
        { ...analysis, points: [eye, { ...eye, x: 1.01 }, { ...eye, y: NaN }, { ...eye, confidence: -0.1 }] },
        frame,
      ),
    ).toEqual([eye]);
    expect(
      analysisMarkers({ ...analysis, points: [{ ...eye, box: { ...eye.box, x: -1 } }] }, frame)[0].box,
    ).toBeUndefined();
  });
  it('clamps only single precision rounding at the right and bottom edges of analysis boxes', () => {
    const markers = (width: number) =>
      analysisMarkers({ ...frame, points: [{ ...eye, box: { x: 0.25, y: 0.25, width, height: 0.75000003 } }] }, frame);
    expect(markers(0.75000003)[0].box).toEqual({ x: 0.25, y: 0.25, width: 0.75, height: 0.75 });
    expect(markers(0.7501)[0].box).toBeUndefined();
  });
  it('uses only visible faces in the matching preview coordinate system', () => {
    const face = {
      boundingBoxX1: 120,
      boundingBoxX2: 360,
      boundingBoxY1: 80,
      boundingBoxY2: 160,
      imageWidth: 1200,
      imageHeight: 800,
      person: null,
      id: '1',
    } satisfies AssetFaceResponseDto;
    expect(faceMarkers([face], rotated)).toEqual([]);
    expect(
      faceMarkers(
        [face, { ...face, boundingBoxX1: 440 }, { ...face, person: { isHidden: true } } as AssetFaceResponseDto],
        frame,
      ),
    ).toHaveLength(1);
    expect(faceMarkers([face], frame)[0].x).toBeCloseTo(0.2);
  });
  it('rotates camera boxes once, separates subject metadata and suppresses stale coordinates after editing', () => {
    const box = {
      kind: 'af_box' as const,
      referenceWidth: 1200,
      referenceHeight: 800,
      centerX: 300,
      centerY: 160,
      width: 120,
      height: 40,
    };
    const exif = { orientation: '6', capture: { regions: [box, { ...box, kind: 'subject' as const }] } };
    expect(cameraMarkers(exif, rotated, false)).toMatchObject([
      { kind: 'focus', x: 0.8, y: 0.25, box: { width: 0.05, height: 0.1 } },
      { kind: 'subject' },
    ]);
    expect(cameraMarkers(exif, rotated, true)).toEqual([]);
    expect(cameraMarkers(exif, frame, false)).toEqual([]);
  });
  it('keeps a flat or transparent preview free of invented points and labels the contrast proxy', () => {
    const sample = { width: 5, height: 3, luma: new Int16Array(15) };
    expect(contrastCenter(sample)).toBeUndefined();
    sample.luma[5] = -1;
    expect(contrastCenter(sample)).toBeUndefined();
    sample.luma[9] = 255;
    expect(contrastCenter(sample)).toEqual({ kind: 'contrast', x: 0.7, y: 0.5 });
  });
  it('measures the nearest intersection and uses image aspect for diagonal distances', () => {
    expect(nearestGuide({ x: 0.8, y: 0.1 }, 'thirds')).toEqual({ x: 1 - 1 / 3, y: 1 / 3 });
    expect(nearestGuide(eye, 'center')).toEqual({ x: 0.5, y: 0.5 });
    expect(guides('golden')[0]).toBeCloseTo(0.381966);
    expect(diagonal({ x: 0, y: 0 }, { x: 1, y: 0 }, { width: 4, height: 3 })).toBeCloseTo(0.8);
  });
  it('uses the largest possible same-ratio crop and round-trips manual edits', () => {
    const target = nearestGuide(eye, 'thirds');
    const crop = alignCrop(eye, target);
    expect(crop.scale).toBeCloseTo(0.84);
    expect(projectPoint(eye, crop).x).toBeCloseTo(target.x);
    expect(projectPoint(eye, crop).y).toBeCloseTo(target.y);
    expect(sourcePoint(projectPoint(eye, crop), crop).y).toBeCloseTo(eye.y);
    expect(alignCrop(target, target)).toEqual(fullFrame);
  });
  it('does not pad the preview or discard the residual error for an impossible alignment', () => {
    const corner = { x: 0, y: 1 };
    const crop = alignCrop(corner, nearestGuide(corner, 'center'));
    expect(crop).toEqual({ x: 0, y: 1 - minScale, scale: minScale });
    expect(projectPoint(corner, crop)).toEqual(corner);
    expect(cutsSubject(crop, [eye])).toBe(true);
    expect(cutsSubject(fullFrame, [eye])).toBe(false);
  });
  it('aligns only the requested portrait axis even at the edge of the other axis', () => {
    const eyes = { x: 0, y: 0.28 };
    const body = { x: 0.45, y: 1 };
    const eyeCrop = alignCrop(eyes, { x: 0, y: 1 / 3 }, 'y');
    const bodyCrop = alignCrop(body, { x: 0.5, y: 1 }, 'x');
    expect(eyeCrop.scale).toBeCloseTo(0.84);
    expect(projectPoint(eyes, eyeCrop).y).toBeCloseTo(1 / 3);
    expect(bodyCrop.scale).toBeCloseTo(0.9);
    expect(projectPoint(body, bodyCrop)).toEqual({ x: 0.5, y: 1 });
  });
  it('clamps panning to the image and keeps the selected subject in view', () => {
    const crop = panCrop({ x: 0.8, y: -1, scale: 0.7 }, eye);
    expect(crop).toEqual({ x: eye.x, y: 0, scale: 0.7 });
    expect(inFrame(projectPoint(eye, crop))).toBe(true);
  });
});
