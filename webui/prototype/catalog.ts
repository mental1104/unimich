export type Point = [number, number];
export type Box = [number, number, number, number];
export type Photo = {
  scenes: string[];
  land: number[];
  cover: number;
  source: string;
  key: string;
  id: string;
  w: number;
  h: number;
  c: Box;
  subject: Point;
  body: Box | null;
  eye: Point;
  hot: Box;
  light: Box;
  path: string;
  relation: string;
  focus?: Point;
  crop?: number;
  noise?: number;
  balance?: number;
  shot: string;
  geom?: [string, string, Point | null, number | null, number[]];
  model: string;
  lens: string;
  date: string;
  focal: number;
  eq: number | null;
  image?: string;
  av: number;
  tv: string;
  iso: number;
  joints?: Point[];
  weight?: number[];
};
export const topics = [
  ['人像构图', '人物站位', '景别与占幅', '人像裁切', '朝向与视线', '多人构图'],
  ['风光构图', '雪山与山峰', '地平线', '天地比例', '湖泊与倒影', '城市天际线', '人物与环境尺度'],
  ['主体与环境', '主体突出程度', '背景视觉干扰', '画面平衡', '空间层次', '极简与留白'],
  ['线条与结构', '引导线', '对称构图', '框架构图', '透视与消失点'],
  ['光影与明暗', '明暗分布', '主体与背景明度差', '逆光与剪影', '高光与阴影'],
  ['色彩关系', '主色分布', '冷暖关系', '色彩对比', '色彩重心'],
  ['相似场景', '同场景盲选', '构图对照', '焦段对照', '拍摄位置与取景变化'],
  ['摄影档案', '机身与镜头', '拍摄参数', '构图习惯', '收藏与评分偏好', '历史变化趋势'],
  ['内容主题', '山川', '旅行', '城市', '人像', '海滩'],
];
export const crop = '人像裁切',
  noise = '背景视觉干扰',
  balance = '画面平衡';
export const categories = [
  [
    '头顶空间过紧',
    '手腕附近截断',
    '手肘附近截断',
    '膝盖附近截断',
    '脚踝附近截断',
    '手部或脚部贴边',
    '身体侧边空间不足',
    '完整全身案例',
  ],
  ['背景抢眼', '头部背景杂乱', '头部背景高亮', '主体与背景融合', '边缘干扰物', '多个视觉中心', '主体突出、背景干净'],
  ['居中与稳定', '主体偏左，右侧配重', '主体偏右，左侧配重', '对角线平衡', '单侧权重集中', '两个重心分离'],
  topics[1].slice(1),
];
export const tips = [
  [
    '试着给发梢再留一点空间，看看紧凑感是否依然成立。',
    '沿手臂看向画外。把边界移到前臂或把手收进来，比较动作是否连贯。',
    '试试把边界移开肘弯，让手臂的走向更明确。',
    '换一个取景高度，比较大腿中段和膝盖附近的切口。',
    '向下多收一点，看看脚下的地面如何交代站姿。',
    '沿边缘扫一圈。多留半步，动作会有怎样的变化？',
    '给身体一侧多一点呼吸空间，也可以保留贴边带来的张力。',
    '从头顶看到落脚处。脚下的地面让你更容易读出站姿吗？',
  ],
  [
    '先看亮部，再回到脸。左右移一步，比较两者的距离。',
    '沿头部轮廓观察背后的纹理。降低机位能否让轮廓落在更单纯的区域？',
    '光斑会吸引视线，也可能勾出发丝。让它离开头部一点再比较。',
    '衣服与背景很接近。换个角度找轮廓光，或保留同色的安静感。',
    '遮住边缘再看一次，比较视线停留的位置。',
    '让视线在几个亮点之间移动，它们是在呼应，还是在分散注意？',
    '背景变化很少。看看哪一处细节让你停在人物身上。',
  ],
  [
    '两个重心靠得近，观察左右留白如何托住人物。',
    '暂时遮住右侧，再看人物与环境如何互相支撑。',
    '左侧的细节接住了视线。少收一点左边，比较人物的分量。',
    '从人物沿斜线看向远景，试试保留两者之间的空隙。',
    '视线停在一侧，另一侧的留白给你怎样的方向感？',
    '第一眼落点和主体不同。试着改变机位，让它们靠近或继续分开。',
  ],
  [
    '沿山脊看向主峰，试着调整峰顶与上边的距离。',
    '看远处海天交界。以它为水平参照，再决定是否保留倾斜。',
    '抬高或压低镜头，观察哪一层最能交代空间。',
    '以远岸为参照，比较倒影和实景各自留下了多少。',
    '看楼顶轮廓的起伏。建筑边缘不能代替真实地平线。',
    '先找到人，再看山体。人物越小，环境的尺度感有何变化？',
  ],
];
export const layers = [
  ['边缘距离', '关键点', '安全距离', '局部放大'],
  ['干扰区域', '主体轮廓', '显著性热力图', '局部高亮', '明度对照'],
  ['重心连线', '主体重心', '视觉重心', '几何中心', '四象限', '显著性分布'],
];
export const defaults = ['主峰与边缘', '地平线', '天地比例', '倒影轴', '天际线', '人物尺度'];
export const src = (p: Photo) => p.image ?? './media/' + p.key + '.jpg';
export function position(p: Photo, [x, y]: Point) {
  return [((x - p.c[0]) * 100) / p.c[2], ((y - p.c[1]) * 100) / p.c[3]];
}
export function height(p: Photo) {
  return p.body ? Math.min(100, position(p, [0, p.body[3]])[1]) - Math.max(0, position(p, [0, p.body[1]])[1]) : 0;
}
export function stats(p: Photo) {
  const fmt = (v: number) => Math.max(0, Math.min(100, v)).toFixed(1) + '%';
  const xy = (pt: Point) =>
    position(p, pt)
      .map((v) => fmt(v))
      .join(' / ');
  return [
    p.focal + ' mm',
    p.eq === null ? '—' : p.eq + ' mm',
    'ƒ/' + p.av,
    p.tv + ' s',
    String(p.iso),
    p.body ? fmt(height(p)) : '—',
    xy(p.subject),
    p.body ? fmt(position(p, [0, p.body[1]])[1]) : '—',
    p.body && p.body[3] < 100 ? fmt(100 - position(p, [0, p.body[3]])[1]) : '—',
    xy(p.eye),
    p.relation,
    p.model,
    p.lens,
  ];
}
export const labels = [
  '实际焦距',
  '等效焦距 · 估',
  '光圈',
  '快门',
  'ISO',
  '人物纵向占幅',
  '主体位置 X / Y',
  '头顶留白',
  '脚下留白',
  '视觉重心 X / Y',
  '主体与环境',
  '机身',
  '镜头',
];
