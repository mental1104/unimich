/** 一次性维护进程的依赖注入边界；不加载 Nest、插件、HTTP 或原后台服务。 */
let environment;

/** setBootstrapConfiguration 绑定由父进程通过stdin传入的数据库配置；不读取或输出凭据。 */
export function setBootstrapConfiguration(value) { environment = value; }

/** ConfigRepository 只向原DatabaseRepository提供本次明确的数据库配置，不参与应用角色配置。 */
export class ConfigRepository {
  /** getEnv 返回只读配置借用；调用者必须先设置本次维护输入。 */
  getEnv() {
    if (!environment) throw new Error('Database maintenance configuration required');
    return {database: environment};
  }
}

/** LoggingRepository 将原迁移诊断统一写到stderr，stdout专留机器结果；不接受对象或查询参数。 */
export class LoggingRepository {
  /** create 返回独立无状态日志对象；context仅供原迁移签名兼容，不持久化。 */
  static create(_context) { return new LoggingRepository(); }
  /** setContext 保留原接口，维护进程已有单一职责不改变全局日志。 */
  setContext(_context) {}
  /** log 输出原迁移阶段文本；非字符串值只输出固定诊断。 */
  log(message) { console.error(typeof message === 'string' ? message : 'Database maintenance event'); }
  /** warn 输出原警告，忽略额外异常对象以免泄露连接信息。 */
  warn(message) { this.log(message); }
  /** error 输出原阶段错误文本，不序列化查询参数。 */
  error(message) { this.log(message); }
  /** debug 维护过程不输出调试对象。 */
  debug(_message) {}
  /** verbose 维护过程不输出详细查询内容。 */
  verbose(_message) {}
}

/** Injectable 保留原类装饰器的构建形式，不建立应用容器。 */
export function Injectable() { return target => target; }
/** InjectKysely 保留原构造参数装饰器，由runtime显式传入Kysely实例。 */
export function InjectKysely() { return () => {}; }
/** GenerateSql 禁止维护进程注册开发SQL收集器，原方法主体保持不变。 */
export function GenerateSql() { return () => {}; }
