import { fullFrame, type Marker } from './composition-geometry.ts';
import { portraitAxes, portraitFrame, portraitPoints, type Portrait } from './portrait-geometry.ts';

const person: Marker = { kind: 'person', x: 0.4, y: 0.5, box: { x: 0.25, y: 0.1, width: 0.3, height: 0.8 } };
const face: Marker = { kind: 'face', x: 0.42, y: 0.21, box: { x: 0.34, y: 0.15, width: 0.16, height: 0.12 } };
const eyes: Marker[] = [
  { kind: 'eye', x: 0.39, y: 0.22 },
  { kind: 'eye', x: 0.45, y: 0.2 },
];
const silhouette: Marker = { ...person, kind: 'silhouette', x: 0.32, y: 0.47 };
const pose: Marker[] = [
  { kind: 'shoulders', x: 0.4, y: 0.3 },
  { kind: 'hips', x: 0.41, y: 0.53 },
  { kind: 'knees', x: 0.43, y: 0.72 },
  { kind: 'ankles', x: 0.44, y: 0.87 },
];
const subject: Portrait = { person, face, silhouette, pose, eyes: { kind: 'eyes', x: 0.42, y: 0.21 } };

describe('Portrait composition', () => {
  it('relates a single face to its own eyes and prioritizes a silhouette without changing the snow anchor', () => {
    const data = [...eyes, face, person, silhouette, ...pose, { kind: 'peak' as const, x: 0.76, y: 0.18 }];
    const [first] = portraitPoints(data, false);
    expect(first.kind).toBe('silhouette');
    expect(first.portrait?.eyes?.x).toBeCloseTo(0.42);
    expect(first.portrait?.eyes?.y).toBeCloseTo(0.21);
    expect(first.portrait?.pose).toEqual(pose);
    expect(portraitPoints(data, true)[0].kind).toBe('peak');
  });
  it('keeps ambiguous people independent and ignores unassociated silhouette and pose', () => {
    const other = { ...person, x: 0.49, box: { ...person.box!, x: 0.34 } };
    const result = portraitPoints([face, ...eyes, person, other, silhouette, ...pose], false);
    expect(result[0].kind).toBe('group');
    expect(result[1].portrait?.eyes).toBeUndefined();
    expect(result[2].portrait?.face).toBeUndefined();
    expect(result.some((p) => p.kind === 'silhouette')).toBe(false);
    expect(result[1].portrait?.pose).toHaveLength(0);
  });
  it('does not average eyes from different faces or treat a pair as a body', () => {
    const group = portraitPoints(
      [face, eyes[0], { ...face, x: 0.82, box: { ...face.box!, x: 0.74 } }, { ...eyes[1], x: 0.82 }],
      false,
    );
    expect(group.some((p) => p.kind === 'eyes')).toBe(false);
    const [pair] = portraitPoints([face, ...eyes], false);
    expect(portraitFrame(pair.portrait!, fullFrame).scale).toBe('face_only');
    expect(portraitAxes(pair.portrait!, fullFrame, 'thirds')).toBeUndefined();
  });
  it('compares the horizontal silhouette and vertical eye line independently', () => {
    const axes = portraitAxes(subject, fullFrame, 'thirds')!;
    expect(axes.dx).toBeCloseTo(0.32 - 1 / 3);
    expect(axes.dy).toBeCloseTo(0.21 - 1 / 3);
    const center = portraitAxes(subject, { x: 0.1, y: 0.05, scale: 0.7 }, 'center')!;
    expect(center.dx).toBeCloseTo((0.32 - 0.1) / 0.7 - 0.5);
    expect(center.dy).toBeCloseTo((0.21 - 0.05) / 0.7 - 0.5);
    expect(portraitAxes(subject, { x: 0, y: 0.32, scale: 0.65 }, 'golden')).toBeUndefined();
  });
  it('checks the visible crop and flags a cut near the knees', () => {
    expect(portraitFrame(subject, fullFrame).scale).toBe('full');
    const cut = portraitFrame(subject, { x: 0.15, y: 0, scale: 0.725 });
    expect(cut.cropped).toBe(true);
    expect(cut.scale).not.toBe('full');
    expect(cut.nearJoint?.kind).toBe('knees');
    expect(portraitFrame({ ...subject, pose: [] }, fullFrame).scale).toBe('figure');
  });
  it('distinguishes a close-up, small figure and waist-up framing with positive evidence', () => {
    expect(portraitFrame({ face: { ...face, box: { ...face.box!, height: 0.42 } }, pose: [] }, fullFrame).scale).toBe(
      'close',
    );
    expect(
      portraitFrame({ person: { ...person, box: { ...person.box!, height: 0.32 } }, pose: [] }, fullFrame).scale,
    ).toBe('environment');
    expect(
      portraitFrame({ person: { ...person, box: { ...person.box!, height: 0.89 } }, pose: pose.slice(0, 2) }, fullFrame)
        .scale,
    ).toBe('waist');
  });
});
