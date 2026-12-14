import type { Point } from '#lib/utils/container-utils.ts';
import {
  inFrame,
  joints,
  nearestGuide,
  projectPoint,
  type Box,
  type Crop,
  type Marker,
  type Rule,
} from './composition-geometry.ts';

export type Portrait = {
  person?: Marker;
  silhouette?: Marker;
  face?: Marker;
  eyes?: Marker;
  pose: Marker[];
  group?: Marker;
};
export type SubjectPoint = Marker & { portrait?: Portrait };

export function contains(box: Box | undefined, point: Point) {
  return !!box && point.x >= box.x && point.y >= box.y && point.x <= box.x + box.width && point.y <= box.y + box.height;
}

function groupOf(points: Marker[]): Marker | undefined {
  const boxes = points.flatMap((p) => (p.box ? [p.box] : []));
  if (boxes.length < 2) return;
  const x = Math.min(...boxes.map((b) => b.x));
  const y = Math.min(...boxes.map((b) => b.y));
  const width = Math.max(...boxes.map((b) => b.x + b.width)) - x;
  const height = Math.max(...boxes.map((b) => b.y + b.height)) - y;
  return { kind: 'group', x: x + width / 2, y: y + height / 2, box: { x, y, width, height } };
}

// 人物和脸都能唯一对应才建立联系。双眼必须落在同一张脸里，不能从一排人中取平均。
export function portraitPoints(raw: Marker[], snow: boolean): SubjectPoint[] {
  const of = (kind: Marker['kind']) => raw.filter((p) => p.kind === kind);
  const people = of('person');
  const faces = of('face');
  const eyes = of('eye');
  const linked = new Map<Marker, Portrait>();
  const pairs: Marker[] = [];
  for (const person of people) linked.set(person, { person, pose: [] });
  for (const face of faces) {
    const owners = people.filter((person) => contains(person.box, face));
    const owner =
      owners.length === 1 && faces.filter((f) => contains(owners[0].box, f)).length === 1 ? owners[0] : undefined;
    const subject: Portrait = (owner && linked.get(owner)) ?? { pose: [] };
    subject.face = face;
    linked.set(face, subject);
    const visible = eyes.filter(
      (eye) => contains(face.box, eye) && faces.filter((f) => contains(f.box, eye)).length === 1,
    );
    for (const eye of visible) linked.set(eye, subject);
    if (visible.length !== 2 || Math.abs(visible[0].x - visible[1].x) <= 0.001) continue;
    const [a, b] = visible;
    subject.eyes = { kind: 'eyes', x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 };
    linked.set(subject.eyes, subject);
    pairs.push(subject.eyes);
  }

  const bodies = [...new Set(linked.values())];
  let mask: Marker | undefined;
  if (bodies.length === 1 && faces.length <= 1 && people.length <= 1) {
    const subject = bodies[0];
    const silhouette = of('silhouette')[0];
    if (
      silhouette &&
      contains(silhouette.box, silhouette) &&
      (!subject.face || contains(silhouette.box, subject.face))
    ) {
      mask = silhouette;
      subject.silhouette = mask;
      linked.set(mask, subject);
    }
    subject.pose = joints.flatMap((kind) => of(kind).slice(0, 1));
  }
  // 优先展示组合范围，多人只保留各自独立的框和眼睛。
  const group = groupOf(people.length > 1 ? people : faces);
  if (group) linked.set(group, { group, pose: [] });
  const peak = of('peak');
  const ordered = [...(group ? [group] : []), ...(mask ? [mask] : []), ...people, ...pairs, ...faces, ...eyes];
  return (snow ? [...peak, ...ordered] : [...ordered, ...peak]).map((p) => ({ ...p, portrait: linked.get(p) }));
}

// 分开看身体的水平构图和眼睛的高度。不能把这两个坐标拼成一个虚构的主体点。
export function portraitAxes(subject: Portrait, crop: Crop, rule: Rule) {
  const anchor = subject.silhouette ?? subject.person;
  if (!anchor || !subject.eyes) return;
  const body = projectPoint(anchor, crop);
  const eyes = projectPoint(subject.eyes, crop);
  if (!inFrame(body) || !inFrame(eyes)) return;
  const vertical = nearestGuide(body, rule).x;
  const horizontal = nearestGuide(eyes, rule).y;
  return { vertical, horizontal, dx: body.x - vertical, dy: eyes.y - horizontal };
}

export function portraitFrame(subject: Portrait, crop: Crop) {
  const anchor = subject.group ?? subject.silhouette ?? subject.person;
  const box = anchor?.box;
  const face = subject.face;
  const pose = subject.pose;
  const seen = (kind: Marker['kind']) => pose.some((p) => p.kind === kind && inFrame(projectPoint(p, crop)));
  const top = box ? (box.y - crop.y) / crop.scale : undefined;
  const bottom = box ? 1 - (box.y + box.height - crop.y) / crop.scale : undefined;
  const height = box ? Math.max(0, 1 - Math.max(top!, 0) - Math.max(bottom!, 0)) : undefined;
  const cropped =
    box &&
    (top! < -0.0001 ||
      bottom! < -0.0001 ||
      box.x < crop.x - 0.0001 ||
      box.x + box.width > crop.x + crop.scale + 0.0001);
  const close = face?.box && face.box.height / crop.scale >= 0.33;
  // 仅由可见关节推断景别，未检出脚踝不能推出半身。
  function classify(): 'multiple' | 'close' | 'face_only' | 'environment' | 'full' | 'waist' | 'figure' {
    if (subject.group) return 'multiple';
    if (close) return 'close';
    if (height === undefined || bottom === undefined) return 'face_only';
    if (!cropped && height <= 0.36) return 'environment';
    if (seen('shoulders') && seen('hips')) {
      if (!cropped && seen('knees') && seen('ankles')) return 'full';
      if (!seen('knees') && !seen('ankles') && bottom < 0.04) return 'waist';
    }
    return 'figure';
  }
  const scale = classify();
  const nearJoint = pose.find((p) => {
    const xy = projectPoint(p, crop);
    return xy.x >= 0 && xy.x <= 1 && Math.abs(1 - xy.y) < 0.035;
  });
  return { anchor, top, bottom, height, scale, cropped, nearJoint } as const;
}
