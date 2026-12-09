/** 仅供隔离测试复用的六监听者实际装配；不启动worker、HTTP监听或模型，也不以空回调替代原监听者。 */
const assert=require('node:assert/strict'),{createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json');
const{Reflector}=r('@nestjs/core'),{MetadataKey}=r('./dist/enum.js'),{EventRepository}=r('./dist/repositories/event.repository.js'),{AssetRepository}=r('./dist/repositories/asset.repository.js'),{WebsocketRepository}=r('./dist/repositories/websocket.repository.js'),{TimelineDateService}=r('./dist/services/timeline-date.service.js'),{IphoneBackupReconciliationService}=r('./dist/services/iphone-backup-reconciliation.service.js'),{NotificationService}=r('./dist/services/notification.service.js'),{StackService}=r('./dist/services/stack.service.js'),{StorageTemplateService}=r('./dist/services/storage-template.service.js'),{WorkflowExecutionService}=r('./dist/services/workflow-execution.service.js'),{WorkflowRepository}=r('./dist/repositories/workflow.repository.js');

/** createMetadataEventListeners 将db/queues/jobs/tasks/io实际测试资源绑定原服务；logger只接固定诊断。
 * options.timeline/references控制原本可停用的队列存在性，不替换业务；返回events与timeline供调用者等待异步发现。
 * 从完整原注册清单反查事件并断言六项及顺序；任一新增/删除/角色变化都会使验收失败。
 */
function createMetadataEventListeners(db,queues,logger,jobs,tasks,io,options){
 const timeline=Object.assign(Object.create(TimelineDateService.prototype),{db,tasks,logger,queue:options.timeline?queues['fork-timeline-date-freeze']:undefined,stopping:false});
 const references=Object.assign(Object.create(IphoneBackupReconciliationService.prototype),{db,logger,role:'microservices',queue:options.references?queues['fork-iphone-references']:undefined,stopping:false});
 const websocket=Object.assign(Object.create(WebsocketRepository.prototype),{server:io}),notification=Object.create(NotificationService.prototype);
 Object.defineProperties(notification,{assetRepository:{value:new AssetRepository(db)},websocketRepository:{value:websocket}});
 const stack=Object.create(StackService.prototype);Object.defineProperties(stack,{assetJobRepository:{value:tasks},jobRepository:{value:jobs}});
 const template=Object.create(StorageTemplateService.prototype);Object.defineProperty(template,'jobRepository',{value:jobs});
 const workflow=Object.create(WorkflowExecutionService.prototype);Object.defineProperties(workflow,{workflowRepository:{value:new WorkflowRepository(db)},jobRepository:{value:jobs}});
 const services=[TimelineDateService,IphoneBackupReconciliationService,NotificationService,StackService,StorageTemplateService,WorkflowExecutionService],instances=[timeline,references,notification,stack,template,workflow],reflector=new Reflector();
 const{services:allServices}=r('./dist/services/index.js');
 const actualServices=allServices.filter(Service=>Object.getOwnPropertyNames(Service.prototype).some(name=>{const fn=Object.getOwnPropertyDescriptor(Service.prototype,name)?.value;if(typeof fn!=='function')return false;const config=reflector.get(MetadataKey.EventConfig,fn);return config?.name==='AssetMetadataExtracted'&&(!config.workers||config.workers.includes('microservices'));}));
 assert.deepEqual(actualServices,services,'All metadata listeners must be represented');
 const events=new EventRepository({get(token){if(token===Reflector)return reflector;const value=instances[services.indexOf(token)];assert(value,'Unknown original event dependency');return value;}},{getWorker:()=> 'microservices'},logger);
 events.setup({services});
 return {events,timeline,notification};
}
module.exports={createMetadataEventListeners};
