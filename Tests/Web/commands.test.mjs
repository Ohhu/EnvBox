import test from 'node:test';
import assert from 'node:assert/strict';
import { menuAvailability, acceptsCommand } from '../../shared/ui/assets/menu-commands.js';
import { installationPrompt, agentSection, agentAction, selectAgent } from '../../shared/ui/assets/agent-settings.js';
import { DemoBackend } from '../../shared/ui/assets/mock.js';

test('native commands respect active vs selected, empty vault and modal state', () => {
  const s = {data:{profiles:[{id:'x'}],activeId:''},view:'system',selected:'x'};
  assert.equal(acceptsCommand('apply',menuAvailability(s)),false);
  s.view='profiles'; assert.ok(acceptsCommand('apply',menuAvailability(s))); assert.ok(!acceptsCommand('deactivate',menuAvailability(s)));
  for (const block of ['sheet','dialog','busy']) assert.ok(!acceptsCommand('new-profile',menuAvailability({...s,[block]:true})));
  assert.ok(!acceptsCommand('export',menuAvailability({...s,data:{profiles:[]}})));
  assert.ok(!acceptsCommand('install-agent-skill',menuAvailability(s)));
});

test('agent settings install exactly the selected target; prompts contain both actual paths', async () => {
 const bridge = new DemoBackend(), data = await bridge.state(); let copied='';const actions=[];
 const context = {data,bridge:{dispatch:(id,args)=>{actions.push([id,args]);return bridge.dispatch(id,args)}},update(){},copy(text){copied=text;}};
 await agentAction('agent-refresh',context);selectAgent('cursor');await agentAction('agent-install',context);
 assert.deepEqual(actions[1],['install-agent-skill',{agent:'cursor'}]);await agentAction('agent-install',context);assert.equal(actions.length,2);
 assert.match(agentSection(data,String),/已安装/);await agentAction('agent-prompt',context);
 assert.equal(copied,installationPrompt(data.cliPath,data.skillPath));for (const text of [data.cliPath,data.skillPath,'CLI_PATH.txt','--version','不同文件','不要读取']) assert.ok(copied.includes(text));
});
