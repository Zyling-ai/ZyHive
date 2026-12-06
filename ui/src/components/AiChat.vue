<template>
  <div class="ai-chat" :class="{ compact, 'has-bg': bgColor, 'drag-active': isDragOver }" :style="rootStyle"
    @dragenter.prevent="onDragEnter"
    @dragover.prevent
    @dragleave="onDragLeave"
    @drop.prevent.stop="handleGlobalDrop">

    <!-- ── 全局拖拽覆盖层（pointer-events:none 避免吸走事件）── -->
    <Transition name="drag-fade">
      <div v-if="isDragOver" class="drag-overlay">
        <div class="drag-overlay-content">
          <div class="drag-overlay-icon">📎</div>
          <div class="drag-overlay-title">松开以附加文件</div>
          <div class="drag-overlay-hint">支持图片 · 代码 · 文本文件</div>
        </div>
      </div>
    </Transition>

    <!-- ── 派遣面板（子成员实时汇报）── -->
    <DispatchPanel
      v-if="currentSessionId"
      :session-id="currentSessionId"
      ref="dispatchPanelRef"
    />

    <!-- 模型不可用警告 banner -->
    <div v-if="props.modelUnavailable" class="model-unavail-banner">
      <span class="mub-icon">
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M12 9v4"/><circle cx="12" cy="17" r=".5"/>
          <path d="M10.3 3.86L1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z"/>
        </svg>
      </span>
      <span>{{ props.modelUnavailable }}</span>
      <router-link to="/config/models" class="mub-action">前往配置 →</router-link>
    </div>

    <!-- ── 消息列表 ── -->
    <!-- 后台任务运行中 banner -->
    <div v-if="runningTaskCount > 0" class="running-tasks-banner">
      <span class="running-dot" />
      <span>后台有 {{ runningTaskCount }} 个任务正在执行中，关闭窗口后仍会继续运行</span>
      <span v-if="resumedTasks.length" class="resumed-list">
        <span v-for="rt in resumedTasks.filter(t => !['done','error','killed'].includes(t.status))" :key="rt.id"
          class="resumed-chip" :class="rt.status">
          {{ rt.status === 'running' ? '⟳' : '🟡' }} {{ rt.label }}
        </span>
      </span>
    </div>

    <div class="chat-messages" ref="msgListRef" @scroll="onMsgListScroll" @click="onMessagesClick">
      <!-- 历史加载中 -->
      <div v-if="historyLoading" class="history-loading">
        <div class="history-loading-dots">
          <span /><span /><span />
        </div>
        <div class="history-loading-text">加载历史对话…</div>
      </div>

      <!-- 未配置模型时的引导空态 -->
      <div v-if="!messages.length && !historyLoading && props.noModel" class="no-model-onboard">
        <div class="no-model-onboard-icon">🔑</div>
        <div class="no-model-onboard-title">还没有配置 AI 模型</div>
        <div class="no-model-onboard-desc">
          需要先添加一个 AI 模型（如 Claude、DeepSeek、GPT-4 等）并填写 API Key，才能开始对话。
        </div>
        <router-link to="/config/models" class="no-model-onboard-btn">
          前往配置模型 →
        </router-link>
      </div>

      <!-- 欢迎语 / 空状态 -->
      <div v-else-if="!messages.length && !historyLoading" class="chat-empty">
        <div v-if="welcomeMessage" class="welcome-msg">{{ welcomeMessage }}</div>
        <div v-if="examples.length" class="examples">
          <div v-for="(ex, i) in examples" :key="i"
            class="example-chip" @click="fillInput(ex)">{{ ex }}</div>
        </div>
      </div>

      <!-- streaming 期间跳过最后一条（正在构建的 assistant 消息），由流式占位符渲染 -->
      <!-- #15 fix: skip messages with no visible content (empty bubbles) -->
      <!-- #16 fix: filter out internal <task-notification> XML injected for Coordinator — 不应作为用户气泡呈现 -->
      <template v-for="(msg, i) in (streaming ? messages.slice(0, -1) : messages).filter(m => (m.text?.trim() || m.images?.length || m.toolCalls?.length || m.options?.length || m.noModelError) && !isSystemSignalMsg(m.text))" :key="i">

        <!-- 用户消息 -->
        <div v-if="msg.role === 'user' && (msg.text?.trim() || msg.images?.length)" class="msg-row user">
          <div class="msg-bubble user">
            <!-- 图片附件 -->
            <div v-if="msg.images?.length" class="msg-images">
              <img v-for="(src, j) in msg.images" :key="j" :src="src" class="msg-img" @click="previewImg(src)" />
            </div>
            <div class="msg-text">{{ msg.text }}</div>
          </div>
        </div>

        <!-- AI 消息 -->
        <div v-else-if="msg.role === 'assistant' && (msg.text?.trim() || msg.toolCalls?.length || msg.thinking)" class="msg-row assistant">
          <div class="msg-col">
            <!-- 思考过程 -->
            <details v-if="msg.thinking" class="thinking-block" :open="showThinking">
              <summary class="thinking-summary">
                <el-icon class="thinking-icon"><ChatRound /></el-icon> 思考过程
                <span class="thinking-len">{{ msg.thinking.length }} 字符</span>
              </summary>
              <pre class="thinking-content">{{ msg.thinking }}</pre>
            </details>

            <!-- ── 工具调用时间线（气泡外，独立展示）── -->
            <div v-if="msg.toolCalls?.length" class="tool-timeline">
              <div v-for="(tc, ti) in msg.toolCalls" :key="ti"
                class="tool-step" :class="tc.status"
                @click="tc._expanded = !tc._expanded">
                <div class="tool-step-header">
                  <!-- 状态指示 -->
                  <span class="tool-step-dot" :class="tc.status">
                    <span v-if="tc.status==='running'" class="tool-spin">⟳</span>
                    <span v-else-if="tc.status==='done'">✓</span>
                    <span v-else-if="tc.status==='error'">✗</span>
                    <span v-else>○</span>
                  </span>
                  <!-- 工具图标 + 名称 -->
                  <span class="tool-step-icon">{{ toolIcon(tc.name) }}</span>
                  <code class="tool-step-name">{{ tc.name }}</code>
                  <!-- 参数摘要 -->
                  <span v-if="tc.input" class="tool-step-summary">{{ toolSummary(tc.name, tc.input) }}</span>
                  <span class="tool-step-flex"/>
                  <!-- 耗时 -->
                  <span v-if="tc.duration" class="tool-step-dur">{{ tc.duration }}</span>
                  <!-- agent_spawn 后台任务实时状态 -->
                  <span v-if="tc.taskId" class="task-badge" :class="tc.taskStatus">
                    <span v-if="tc.taskStatus === 'pending'">🟡 排队中</span>
                    <span v-else-if="tc.taskStatus === 'running'">
                      <span class="tool-spin">⟳</span> 执行中
                      <span v-if="tc.taskStartedAt" class="task-elapsed">{{ fmtElapsed(tc.taskStartedAt) }}</span>
                    </span>
                    <span v-else-if="tc.taskStatus === 'done'">✅ 完成</span>
                    <span v-else-if="tc.taskStatus === 'error'">❌ 失败</span>
                    <span v-else-if="tc.taskStatus === 'killed'">🛑 已终止</span>
                  </span>
                  <!-- 展开箭头 -->
                  <span class="tool-step-chevron">{{ tc._expanded ? '▲' : '▼' }}</span>
                </div>
                <!-- 详情（可展开）-->
                <div v-if="tc._expanded" class="tool-step-body" @click.stop>
                  <!-- edit 工具统一 Diff 视图（对齐主流 Harness 体验） -->
                  <div v-if="parseEditDiff(tc)" class="tool-section">
                    <div class="tool-label">
                      <span>DIFF · {{ parseEditDiff(tc)!.path }}</span>
                      <button v-if="tc.id" class="tool-audit-btn" @click.stop="openToolAuditDrawer(tc)" title="查看完整 input / output">
                        🔍 详情
                      </button>
                    </div>
                    <div class="tool-diff">
                      <div v-for="(line, li) in parseEditDiff(tc)!.removed" :key="'r'+li" class="diff-line diff-del">- {{ line }}</div>
                      <div v-for="(line, li) in parseEditDiff(tc)!.added" :key="'a'+li" class="diff-line diff-add">+ {{ line }}</div>
                    </div>
                  </div>
                  <div v-else-if="tc.input" class="tool-section">
                    <div class="tool-label">
                      <span>INPUT</span>
                      <button v-if="tc.id" class="tool-audit-btn" @click.stop="openToolAuditDrawer(tc)" title="查看完整 input / output（含 200 KiB 以上溢出 blob）">
                        🔍 详情
                      </button>
                    </div>
                    <pre class="tool-pre">{{ fmtJson(tc.input) }}</pre>
                  </div>
                  <div v-if="tc.result" class="tool-section">
                    <div class="tool-label">
                      <span>OUTPUT</span>
                      <button v-if="tc.id && !tc.input" class="tool-audit-btn" @click.stop="openToolAuditDrawer(tc)">
                        🔍 详情
                      </button>
                    </div>
                    <pre class="tool-pre result">{{ tc.result.slice(0, 3000) }}{{ tc.result.length > 3000 ? '\n… (截断)' : '' }}</pre>
                  </div>
                </div>
                <!-- show_image: image preview always visible below the tool card -->
                <div v-if="tc.mediaUrl" class="tool-media-preview" @click.stop>
                  <img :src="tc.mediaUrl" class="tool-media-img" @click="previewImg(tc.mediaUrl!)" />
                </div>
                <!-- send_file (web UI): file download card -->
                <div v-if="tc.fileCard" class="tool-file-card" @click.stop>
                  <a :href="tc.fileCard.url" target="_blank" download class="tool-file-link">
                    <span class="tool-file-icon">📎</span>
                    <span class="tool-file-name">{{ tc.fileCard.name }}</span>
                    <span class="tool-file-size">{{ tc.fileCard.size }}</span>
                    <span class="tool-file-dl">↓ 下载</span>
                  </a>
                </div>
              </div>
            </div>

            <!-- 消息气泡（仅文字，无工具内容）-->
            <div class="msg-bubble assistant">
              <!-- 未配置模型：友好提示卡 -->
              <div v-if="msg.noModelError" class="no-model-card">
                <div class="no-model-icon">🤖</div>
                <div class="no-model-body">
                  <div class="no-model-title">还没有配置 AI 模型</div>
                  <div class="no-model-desc">需要先添加一个模型（如 Claude、GPT-4 等）并填写 API Key，才能开始对话。</div>
                  <router-link to="/config/models" class="no-model-btn">去配置模型 →</router-link>
                </div>
              </div>
              <!-- 正文 -->
              <div v-else-if="msg.text" class="msg-text" v-html="renderMd(msg.text)" />

              <!-- 错误中断标记：保留原回复内容不被覆盖，只在末尾打一个 footer -->
              <div v-if="msg.truncatedByError" class="truncated-footer">
                <el-icon><Warning /></el-icon> 回复因错误中断，以上内容为已生成部分
              </div>
              <div v-else-if="msg.stoppedByUser" class="stopped-footer">
                ⏹ 已手动停止生成，以上内容已保留
              </div>

              <!-- Apply card（给 agent-creation 页用） -->
              <div v-if="msg.applyData && props.applyable" class="apply-card">
                <div class="apply-preview">
                  <div v-for="(val, key) in msg.applyData" :key="key" class="apply-row">
                    <span class="apply-key">{{ key }}</span>
                    <span class="apply-val">{{ String(val).slice(0, 60) }}{{ String(val).length > 60 ? '…' : '' }}</span>
                  </div>
                </div>
                <button class="apply-btn" @click="$emit('apply', msg.applyData!)">
                  应用到表单 ↙
                </button>
              </div>

              <!-- 操作栏 -->
              <div class="msg-actions">
                <button class="act-btn" @click="copyMsg(msg.text)" :title="copied === i ? '已复制' : '复制'">
                  <el-icon v-if="copied === i"><Check /></el-icon><el-icon v-else><CopyDocument /></el-icon>
                </button>
                <button class="act-btn" @click="retryMsg(i)" title="重试">↺</button>
                <!-- 手动触发：当自动解析失败时可手动点 -->
                <button v-if="props.applyable && !msg.applyData && hasJsonBlock(msg.text)"
                  class="act-btn apply-manual-btn"
                  @click="manualApply(msg)"
                  title="检测到配置 JSON，点击应用">
                  <el-icon><Setting /></el-icon> 应用配置
                </button>
                <!-- Token 使用量 + 缓存命中 + 运行追踪 -->
                <span v-if="msg.tokenUsage" class="msg-token-usage">
                  ↑ {{ msg.tokenUsage.input.toLocaleString() }} ↓ {{ msg.tokenUsage.output.toLocaleString() }}
                  <span v-if="msg.tokenUsage.cacheRead && msg.tokenUsage.cacheRead > 0" class="msg-cache-badge" title="Prompt 缓存命中率">
                    ⚡ 缓存 {{ calcCacheRate(msg.tokenUsage.input, msg.tokenUsage.cacheRead) }}%
                  </span>
                </span>
                <router-link v-if="msg.runId" to="/automation?tab=runs" class="msg-trace-link" :title="`运行记录 ${msg.runId}`">
                  追踪 →
                </router-link>
              </div>

            </div><!-- end msg-bubble -->

            <!-- Option chips：AI 给出选项时显示为可点击按钮 -->
            <div v-if="msg.options && msg.options.length" class="option-chips">
              <button v-for="(opt, oi) in msg.options" :key="oi"
                class="option-chip"
                @click="fillInput(opt)">
                {{ opt }}
              </button>
            </div>
          </div><!-- /msg-col -->
        </div><!-- /msg-row.assistant -->

        <!-- 系统提示 / 错误 -->
        <div v-else-if="msg.role === 'system'" class="msg-row system">
          <div :class="['msg-system', msg.sysKind === 'error' ? 'is-error' : '']">
            <el-icon v-if="msg.sysKind === 'error'" class="sys-icon"><CircleCloseFilled /></el-icon>
            <span>{{ msg.text }}</span>
          </div>
        </div>

      </template>

      <!-- 流式占位 -->
      <div v-if="streaming" class="msg-row assistant">
        <div class="msg-col">
          <!-- 流式思考（始终可见可折叠，默认展开让深度推理透明可控） -->
          <details v-if="streamThinking" class="thinking-block" :open="showThinking || !streamText">
            <summary class="thinking-summary">
              <el-icon class="thinking-icon"><ChatRound /></el-icon>
              <span>{{ streamText ? '已完成思考' : '深度思考中…' }}</span>
              <span class="thinking-len">{{ streamThinking.length }} 字符</span>
            </summary>
            <pre class="thinking-content">{{ streamThinking }}<span v-if="!streamText" class="blink">▊</span></pre>
          </details>
          <!-- 流式工具调用时间线 -->
          <div v-if="streamToolCalls.length" class="tool-timeline">
            <div v-for="(tc, ti) in streamToolCalls" :key="ti"
              class="tool-step" :class="tc.status"
              @click="tc._expanded = !tc._expanded">
              <div class="tool-step-header">
                <span class="tool-step-dot" :class="tc.status">
                  <span v-if="tc.status==='running'" class="tool-spin">⟳</span>
                  <span v-else-if="tc.status==='done'">✓</span>
                  <span v-else-if="tc.status==='error'">✗</span>
                </span>
                <span class="tool-step-icon">{{ toolIcon(tc.name) }}</span>
                <code class="tool-step-name">{{ tc.name }}</code>
                <span v-if="tc.input" class="tool-step-summary">{{ toolSummary(tc.name, tc.input) }}</span>
                <span class="tool-step-flex"/>
                <span v-if="tc.duration" class="tool-step-dur">{{ tc.duration }}</span>
                <span v-if="tc.taskId" class="task-badge" :class="tc.taskStatus">
                  <span v-if="tc.taskStatus === 'pending'">🟡 排队中</span>
                  <span v-else-if="tc.taskStatus === 'running'">
                    <span class="tool-spin">⟳</span> 执行中
                    <span v-if="tc.taskStartedAt" class="task-elapsed">{{ fmtElapsed(tc.taskStartedAt) }}</span>
                  </span>
                  <span v-else-if="tc.taskStatus === 'done'">✅ 完成</span>
                  <span v-else-if="tc.taskStatus === 'error'">❌ 失败</span>
                  <span v-else-if="tc.taskStatus === 'killed'">🛑 已终止</span>
                </span>
                <span class="tool-step-chevron">{{ tc._expanded ? '▲' : '▼' }}</span>
              </div>
              <div v-if="tc._expanded" class="tool-step-body" @click.stop>
                <div v-if="tc.input" class="tool-section">
                  <div class="tool-label">INPUT</div>
                  <pre class="tool-pre">{{ fmtJson(tc.input) }}</pre>
                </div>
                <div v-if="tc.result" class="tool-section">
                  <div class="tool-label">OUTPUT</div>
                  <pre class="tool-pre result">{{ tc.result.slice(0, 3000) }}</pre>
                </div>
              </div>
              <!-- show_image: image preview -->
              <div v-if="tc.mediaUrl" class="tool-media-preview" @click.stop>
                <img :src="tc.mediaUrl" class="tool-media-img" @click="previewImg(tc.mediaUrl!)" />
              </div>
              <!-- send_file (web UI): file download card -->
              <div v-if="tc.fileCard" class="tool-file-card" @click.stop>
                <a :href="tc.fileCard.url" target="_blank" download class="tool-file-link">
                  <span class="tool-file-icon">📎</span>
                  <span class="tool-file-name">{{ tc.fileCard.name }}</span>
                  <span class="tool-file-size">{{ tc.fileCard.size }}</span>
                  <span class="tool-file-dl">↓ 下载</span>
                </a>
              </div>
            </div>
          </div>
          <!-- 流式文字气泡 -->
          <div class="msg-bubble assistant" v-if="streamText || !streamToolCalls.length">
            <div v-if="!streamText && !streamToolCalls.length" class="typing-dots">
              <span /><span /><span />
            </div>
            <div v-if="streamText" class="msg-text" v-html="renderMd(streamText)" />
            <span v-if="streamText" class="blink">▊</span>
          </div>
        </div>
      </div>

      <!-- ── 对话内高风险操作实时审批卡（对齐 Claude Code / Codex 内联审批体验）── -->
      <div v-if="chatPendingApprovals.length" class="inline-approval-stack">
        <div v-for="req in chatPendingApprovals" :key="req.id" class="inline-approval-card">
          <div class="ia-head">
            <span class="ia-badge">🛡️ 待审批操作</span>
            <strong class="ia-title">{{ approvalActionLabel(req.toolName) }}</strong>
            <code class="ia-tool">{{ req.toolName }}</code>
            <span class="ia-spacer" />
            <span class="ia-countdown">{{ approvalCountdown(req.expiresAt) }}</span>
          </div>
          <pre v-if="req.input" class="ia-input">{{ formatApprovalInput(req.input) }}</pre>
          <div class="ia-actions">
            <input
              v-model="approvalReasons[req.id]"
              type="text"
              class="ia-reason"
              placeholder="可选：填写审批备注或拒绝原因…"
              @keydown.enter.prevent="handleInlineApproval(req.id, true)"
            />
            <button class="ia-btn deny" :disabled="approvalBusy[req.id]" @click="handleInlineApproval(req.id, false)">
              ✕ 拒绝
            </button>
            <button class="ia-btn approve" :disabled="approvalBusy[req.id]" @click="handleInlineApproval(req.id, true)">
              ✓ 允许执行
            </button>
          </div>
        </div>
      </div>
    </div>

    <!-- ── 图片预览弹窗 ── -->
    <div v-if="previewSrc" class="img-preview-mask" @click="previewSrc = ''">
      <img :src="previewSrc" class="img-preview-full" />
    </div>

    <!-- ── 只读提示条（非面板渠道会话）── -->
    <div v-if="props.readOnly" class="readonly-banner">
      <span class="readonly-icon">
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <rect x="3" y="11" width="18" height="11" rx="2" ry="2"/>
          <path d="M7 11V7a5 5 0 0 1 10 0v4"/>
        </svg>
      </span>
      <span>{{ props.readOnlyReason || '此对话来自外部渠道，仅可查看历史，不支持在面板中回复' }}</span>
    </div>

    <!-- ── 输入区 ── -->
    <div v-if="!props.readOnly" class="chat-input-area">
      <!-- ── 悬浮斜杠指令面板（输入 / 自动唤出，对齐 Claude Code / Codex / OpenCode）── -->
      <div v-if="showSlashMenu && filteredSlashCommands.length" class="slash-menu" role="listbox">
        <div class="slash-menu-head">快捷指令 · ↑↓ 选择 · Enter / Tab 执行</div>
        <button
          v-for="(cmd, ci) in filteredSlashCommands"
          :key="cmd.cmd"
          type="button"
          class="slash-item"
          :class="{ active: ci === slashActiveIdx }"
          @mousedown.prevent="runSlashCommand(cmd)"
          @mouseenter="slashActiveIdx = ci"
        >
          <span class="slash-icon">{{ cmd.icon }}</span>
          <code class="slash-cmd">{{ cmd.cmd }}</code>
          <span class="slash-desc">{{ cmd.desc }}</span>
        </button>
      </div>

      <!-- ── Harness 实时状态条（上下文占用 / 一键压缩 / 缓存命中 / Esc 停止）── -->
      <div v-if="showHarnessBar" class="harness-bar">
        <span class="hb-item" :class="contextLevelClass" title="当前会话上下文估算（约 50k 自动压缩）">
          📊 上下文 ~{{ fmtTokens(sessionTokenEstimate) }}
        </span>
        <button
          v-if="currentSessionId && !streaming && messages.length >= 4"
          type="button"
          class="hb-btn"
          :disabled="compacting"
          @click="triggerManualCompact"
          title="手动压缩较早对话以释放上下文与降低 Token 消耗（/compact）"
        >
          {{ compacting ? '🗜️ 压缩中…' : '🗜️ 压缩上下文' }}
        </button>
        <span v-if="lastCacheHitRate > 0" class="hb-cache" title="上一轮 Prompt 缓存命中率">
          ⚡ 缓存命中 {{ lastCacheHitRate }}%
        </span>
        <span class="hb-spacer" />
        <span v-if="streaming" class="hb-stop-hint">按 Esc 或点击停止按钮可立即中断</span>
        <span v-else class="hb-slash-hint">输入 <code>/</code> 呼出指令</span>
      </div>

      <!-- 附件预览条（图片 + 文件）-->
      <div v-if="pendingImages.length || pendingFiles.length" class="attachments-bar">
        <!-- 图片缩略图 -->
        <div v-for="(src, i) in pendingImages" :key="'img-'+i" class="attach-thumb">
          <img :src="src" />
          <button class="remove-attach" @click="removeImage(i)">×</button>
        </div>
        <!-- 文件芯片（文本 + 二进制） -->
        <div v-for="(f, i) in pendingFiles" :key="'file-'+i"
          :class="['attach-file-chip', { 'attach-file-uploading': f.uploading, 'attach-file-error': f.uploadError }]">
          <span class="attach-file-icon">{{ f.uploading ? '⏳' : f.uploadError ? '❌' : fileTypeIcon(f.name) }}</span>
          <span class="attach-file-name">{{ f.name }}</span>
          <span class="attach-file-size">
            {{ f.uploading ? '上传中…' : f.uploadError ? f.uploadError : f.size ? formatFileSize(f.size) : formatFileSize(f.content.length) }}
          </span>
          <button v-if="!f.uploading" class="attach-file-remove" @click="pendingFiles.splice(i, 1)">×</button>
        </div>
      </div>

      <!-- 轻量档位 chip：点击追加 hashtag 到输入末尾, AI 据此调节回复风格 -->
      <div v-if="!inputText && !pendingImages.length && !pendingFiles.length" class="mode-chips">
        <span
          v-for="chip in modeChips"
          :key="chip.tag"
          class="mode-chip"
          :title="chip.hint"
          @click="appendModeChip(chip.tag)"
        >{{ chip.tag }}</span>
      </div>

      <div class="input-row">
        <div class="textarea-wrap">
          <textarea
            ref="inputRef"
            v-model="inputText"
            :placeholder="props.noModel ? '请先配置 AI 模型才能开始对话…' : (placeholder || '输入消息或 / 指令… (Enter 发送 · Shift+Enter 换行 · ↑ 历史指令)')"
            :disabled="streaming || historyLoading || props.noModel"
            rows="1"
            class="chat-textarea"
            @keydown="onTextareaKeydown"
            @paste="handlePaste"
            @input="autoGrow"
          />
        </div>
        <div class="input-actions">
          <!-- 通用文件上传 -->
          <label class="icon-btn" title="附加文件（图片/代码/文本）">
            <el-icon><Paperclip /></el-icon>
            <input type="file" multiple hidden @change="handleFileSelect" />
          </label>
          <!-- 实时停止按钮（流式生成期间替换发送按钮） -->
          <button
            v-if="streaming"
            type="button"
            class="stop-btn"
            :disabled="stopping"
            title="立即停止本轮生成（Esc）"
            @click="stopCurrentTurn"
          >
            <span class="stop-square" />
            <span class="stop-label">{{ stopping ? '停止中' : '停止' }}</span>
          </button>
          <!-- 发送 -->
          <button v-else class="send-btn" :disabled="historyLoading || props.noModel || (!inputText.trim() && !pendingImages.length && !pendingFiles.length) || pendingFiles.some(f => f.uploading)"
            @click="send">
            <span>↑</span>
          </button>
        </div>
      </div>

      <div class="input-hint">Enter 发送 · Shift+Enter 换行 · / 快捷指令 · ↑ 回溯历史 · 拖拽文件</div>
    </div>

    <!-- F-03: 工具调用全量审计 drawer -->
    <el-drawer v-model="toolAuditDrawerOpen" :title="toolAuditDrawerTitle" direction="rtl" size="640px" destroy-on-close>
      <div v-if="toolAuditDrawerLoading" style="padding:20px;color:#94a3b8">加载中…</div>
      <div v-else-if="toolAuditDrawerError" style="padding:20px;color:#f56c6c">{{ toolAuditDrawerError }}</div>
      <div v-else-if="toolAuditDrawerData" class="tool-audit-drawer">
        <div class="ta-meta">
          <div><strong>工具：</strong> <code>{{ toolAuditDrawerData.name }}</code></div>
          <div><strong>耗时：</strong> {{ toolAuditDrawerData.durationMs ?? 0 }} ms</div>
          <div v-if="toolAuditDrawerData.sessionId"><strong>Session：</strong> <code style="font-size:11px">{{ toolAuditDrawerData.sessionId }}</code></div>
          <div><strong>ID：</strong> <code style="font-size:11px">{{ toolAuditDrawerData.toolCallId }}</code></div>
          <div v-if="toolAuditDrawerData.error" style="color:#f56c6c"><strong>错误：</strong> {{ toolAuditDrawerData.error }}</div>
        </div>
        <div class="ta-section">
          <div class="ta-label">
            <span>INPUT（完整）</span>
            <button class="ta-copy-btn" @click="copyToClipboard(formatAuditValue(toolAuditDrawerData.input))">复制</button>
          </div>
          <pre class="ta-pre">{{ formatAuditValue(toolAuditDrawerData.input) }}</pre>
        </div>
        <div class="ta-section">
          <div class="ta-label">
            <span>OUTPUT（完整）</span>
            <button class="ta-copy-btn" @click="copyToClipboard(toolAuditDrawerData.result || '')">复制</button>
            <span class="ta-size">{{ (toolAuditDrawerData.result?.length ?? 0).toLocaleString() }} chars</span>
          </div>
          <pre class="ta-pre result">{{ toolAuditDrawerData.result || '(空)' }}</pre>
        </div>
      </div>
    </el-drawer>

  </div>
</template>

<script setup lang="ts">
import { ref, computed, reactive, nextTick, onMounted, onUnmounted, watch } from 'vue'
import { chatSSE, resumeSSE, getSessionStatus, stopChat, compactSession, sessions as sessionsApi, tasks as tasksApi, type ChatParams } from '../api'
import { apiURL } from '../api/base'
import { useApprovals, approve as approveToolCall, deny as denyToolCall } from '../composables/useApprovals'
import DispatchPanel from './DispatchPanel.vue'

// ── Props ─────────────────────────────────────────────────────────────────
interface Props {
  agentId: string
  /** 指定要续接的 session ID（可选），不传则自动新建 */
  sessionId?: string
  /** 注入到系统提示的额外上下文（页面场景、表单状态等） */
  context?: string
  /** 场景标签，传给后端用于日志 */
  scenario?: string
  /** skill-studio 专用：限制工具操作到该技能目录（沙箱） */
  skillId?: string
  placeholder?: string
  welcomeMessage?: string
  /** 快捷示例 chips */
  examples?: string[]
  /** 是否展开显示思考过程 */
  showThinking?: boolean
  /** 紧凑模式（用于侧边栏等窄场景） */
  compact?: boolean
  /** 预设背景色（可选） */
  bgColor?: string
  /** 组件高度（CSS 值），默认 100% */
  height?: string
  /** 初始消息列表 */
  initialMessages?: ChatMsg[]
  /** 是否允许在 apply card 上显示「应用」按钮 */
  applyable?: boolean
  /** 未配置模型时传 true，显示引导并禁用输入 */
  noModel?: boolean
  /** 只读模式：禁用输入框和发送按钮，仅展示历史消息（用于查看非面板渠道会话） */
  readOnly?: boolean
  /** 只读模式的提示文字（覆盖默认文案） */
  readOnlyReason?: string
  /** 模型不可用警告文案（如绑定的 API Key 已失效），传此字符串即显示顶部警告条 */
  modelUnavailable?: string | null
}

const props = withDefaults(defineProps<Props>(), {
  examples: () => [],
  showThinking: false,
  compact: false,
  applyable: false,
})

// ── Emits ─────────────────────────────────────────────────────────────────
const emit = defineEmits<{
  (e: 'message', text: string, images: string[]): void
  (e: 'response', text: string): void
  (e: 'apply', data: Record<string, string>): void
  (e: 'session-change', sessionId: string): void  // fired when a new session is created
  (e: 'streaming-change', streaming: boolean): void  // fired when streaming starts/stops
  (e: 'dispatch', agentId: string, agentName: string, avatarColor: string, taskId: string): void  // fired when agent_spawn is called
  (e: 'task-handled', taskId: string): void  // fired when agent_result returns — LLM already handled the result
}>()

// ── Types ─────────────────────────────────────────────────────────────────
interface ToolCallEntry {
  id: string
  name: string
  input?: string
  result?: string
  status: 'running' | 'done' | 'error'
  _expanded?: boolean
  duration?: string
  _startedAt?: number
  // agent_spawn specific: background task tracking
  taskId?: string
  taskStatus?: 'pending' | 'running' | 'done' | 'error' | 'killed'
  taskStartedAt?: number
  // show_image tool: URL to render as an <img> in the tool card
  mediaUrl?: string
  // send_file tool (web UI): file download card
  fileCard?: { url: string; name: string; size: string }
}

interface PendingFile {
  name: string
  content: string       // text content (text files) OR empty string (binary)
  uploadPath?: string   // workspace-relative path for binary uploads
  uploading?: boolean
  uploadError?: string
  size?: number
}

export interface ChatMsg {
  role: 'user' | 'assistant' | 'system'
  text: string
  images?: string[]
  thinking?: string
  toolCalls?: ToolCallEntry[]
  applyData?: Record<string, string>
  /** Quick-reply option chips parsed from AI response */
  options?: string[]
  /** Special error: no model configured */
  noModelError?: boolean
  /** Token usage for this assistant message */
  tokenUsage?: { input: number; output: number; cacheRead?: number }
  /** Durable SQLite run ID for trace inspection */
  runId?: string
  /** System-message sub-kind: 'error' renders with red tint; 'info' default gray */
  sysKind?: 'error' | 'info'
  /** Marker on an assistant bubble: the reply was truncated by an error */
  truncatedByError?: boolean
  /** Marker on an assistant bubble: the reply was stopped by the user */
  stoppedByUser?: boolean
}

// ── State ─────────────────────────────────────────────────────────────────
const messages = ref<ChatMsg[]>(props.initialMessages ? [...props.initialMessages] : [])
const inputText = ref('')
const pendingImages = ref<string[]>([])
const pendingFiles = ref<PendingFile[]>([])

// ── 中文企业办公常用快捷档位 chip ──
const modeChips = [
  { tag: '#简答', hint: '直接给结论，适合高层快速决策' },
  { tag: '#深思考', hint: '多步深度推理，完整展示分析思路' },
  { tag: '#公文风', hint: '正式中文职场/公文/汇报邮件风格' },
  { tag: '#表格输出', hint: '用结构化表格呈现方案、对比与清单' },
  { tag: '#急', hint: '优先给最快可落地的处理方案' },
]

// ── Harness 状态（实时停止 / 上下文估算 / 缓存命中 / 手动压缩 / 输入历史）──
const stopping = ref(false)
const compacting = ref(false)
const sessionTokenEstimate = ref(0)
const lastCacheHitRate = ref(0)
const lastRunId = ref('')
const inputHistory = ref<string[]>([])
const historyCursor = ref(-1)

const showHarnessBar = computed(() =>
  !props.compact && (streaming.value || sessionTokenEstimate.value > 0 || lastCacheHitRate.value > 0 || messages.value.length >= 2)
)

const contextLevelClass = computed(() => {
  if (sessionTokenEstimate.value >= 45000) return 'ctx-danger'
  if (sessionTokenEstimate.value >= 32000) return 'ctx-warn'
  return 'ctx-normal'
})

function fmtTokens(n: number): string {
  if (!n || n <= 0) return '0'
  if (n >= 1000) return `${(n / 1000).toFixed(1)}k`
  return String(n)
}

function calcCacheRate(input: number, cacheRead: number): number {
  const denom = (input || 0) + (cacheRead || 0)
  if (denom <= 0) return 0
  return Math.min(100, Math.round((cacheRead / denom) * 100))
}

// ── 对话内高风险操作实时审批卡（useApprovals）──
const approvalsStore = useApprovals()
const approvalReasons = reactive<Record<string, string>>({})
const approvalBusy = reactive<Record<string, boolean>>({})
const approvalNow = ref(Date.now())
let approvalClock: ReturnType<typeof setInterval> | null = null

const chatPendingApprovals = computed(() => {
  const list = approvalsStore.pending.value || []
  return list.filter(req => {
    if (req.agentId !== props.agentId) return false
    if (currentSessionId.value && req.sessionId && req.sessionId !== currentSessionId.value) return false
    return true
  })
})

function approvalActionLabel(toolName: string): string {
  if (toolName === 'exec' || toolName === 'bash') return '执行系统命令'
  if (toolName === 'write' || toolName === 'edit') return '修改工作区文件'
  if (toolName.startsWith('biz__')) return '调用企业业务系统接口'
  if (toolName.startsWith('mcp__')) return '调用外部 MCP 工具'
  if (toolName === 'web_fetch' || toolName === 'browser') return '访问外部网络资源'
  return '执行受控工具操作'
}

function approvalCountdown(expiresAt: string): string {
  void approvalNow.value
  const leftSec = Math.max(0, Math.floor((new Date(expiresAt).getTime() - Date.now()) / 1000))
  if (leftSec <= 0) return '即将超时'
  const m = Math.floor(leftSec / 60)
  const s = leftSec % 60
  return m > 0 ? `剩余 ${m}分${s}秒` : `剩余 ${s}秒`
}

function formatApprovalInput(inp: any): string {
  if (inp == null) return ''
  try {
    const str = typeof inp === 'string' ? inp : JSON.stringify(inp, null, 2)
    return str.length > 600 ? str.slice(0, 600) + '\n…' : str
  } catch {
    return String(inp)
  }
}

async function handleInlineApproval(id: string, allow: boolean) {
  approvalBusy[id] = true
  try {
    const reason = (approvalReasons[id] || '').trim()
    if (allow) {
      await approveToolCall(id, reason)
    } else {
      await denyToolCall(id, reason || '管理员在对话中拒绝执行')
    }
    delete approvalReasons[id]
  } finally {
    approvalBusy[id] = false
  }
}

// ── 悬浮斜杠指令面板（对齐 Claude Code / Codex / OpenCode）──
interface SlashCmd {
  cmd: string
  icon: string
  desc: string
  run: () => void | Promise<void>
}

const slashActiveIdx = ref(0)

const slashCommands: SlashCmd[] = [
  {
    cmd: '/compact',
    icon: '🗜️',
    desc: '压缩较早历史上下文，节省 Token 并提升长对话稳定性',
    run: () => triggerManualCompact(),
  },
  {
    cmd: '/think',
    icon: '🧠',
    desc: '开启深度思考模式（自动附带 #深思考）',
    run: () => { inputText.value = '#深思考 '; nextTick(() => inputRef.value?.focus()) },
  },
  {
    cmd: '/fast',
    icon: '⚡',
    desc: '极速结论模式（自动附带 #简答）',
    run: () => { inputText.value = '#简答 '; nextTick(() => inputRef.value?.focus()) },
  },
  {
    cmd: '/doc',
    icon: '📄',
    desc: '正式中文公文 / 邮件 / 汇报风格（#公文风）',
    run: () => { inputText.value = '#公文风 '; nextTick(() => inputRef.value?.focus()) },
  },
  {
    cmd: '/table',
    icon: '📊',
    desc: '以结构化对比表格呈现分析结果（#表格输出）',
    run: () => { inputText.value = '#表格输出 '; nextTick(() => inputRef.value?.focus()) },
  },
  {
    cmd: '/new',
    icon: '✨',
    desc: '清空当前对话，开启全新会话',
    run: () => {
      startNewSession()
      emit('session-change', '')
      inputText.value = ''
    },
  },
  {
    cmd: '/status',
    icon: '📋',
    desc: '查看当前会话上下文估算、缓存命中率与运行编号',
    run: () => {
      const parts = [
        `会话 ID：${currentSessionId.value || '（尚未建立）'}`,
        `上下文估算：~${fmtTokens(sessionTokenEstimate.value)} tokens`,
        lastCacheHitRate.value > 0 ? `最近缓存命中：${lastCacheHitRate.value}%` : '最近缓存命中：暂无',
        lastRunId.value ? `最近运行追踪 ID：${lastRunId.value}` : '',
      ].filter(Boolean)
      messages.value.push({ role: 'system', sysKind: 'info', text: '📋 ' + parts.join(' · ') })
      inputText.value = ''
      scrollBottom(true)
    },
  },
  {
    cmd: '/help',
    icon: '❓',
    desc: '查看所有快捷指令与快捷键说明',
    run: () => {
      messages.value.push({
        role: 'system',
        sysKind: 'info',
        text: '快捷指令：/compact 压缩上下文 · /think 深度思考 · /fast 简答 · /doc 公文风 · /table 表格输出 · /new 新对话 · /status 会话状态。快捷键：Esc 停止生成 · ↑ 回溯上一条输入 · Shift+Enter 换行。',
      })
      inputText.value = ''
      scrollBottom(true)
    },
  },
]

const showSlashMenu = computed(() => {
  if (streaming.value || props.readOnly) return false
  const t = inputText.value
  return t.startsWith('/') && !t.includes('\n') && !t.includes(' ')
})

const filteredSlashCommands = computed(() => {
  if (!showSlashMenu.value) return []
  const q = inputText.value.trim().toLowerCase()
  return slashCommands.filter(c => c.cmd.toLowerCase().startsWith(q))
})

watch(filteredSlashCommands, () => { slashActiveIdx.value = 0 })

function runSlashCommand(cmd: SlashCmd) {
  inputText.value = ''
  nextTick(() => {
    if (inputRef.value) inputRef.value.style.height = 'auto'
  })
  void cmd.run()
}

async function triggerManualCompact() {
  if (compacting.value || streaming.value) return
  if (!currentSessionId.value) {
    messages.value.push({ role: 'system', sysKind: 'info', text: '当前为新会话，暂无可压缩的历史记录。' })
    scrollBottom(true)
    return
  }
  compacting.value = true
  try {
    const res = await compactSession(props.agentId, currentSessionId.value)
    if (!res.compacted) {
      messages.value.push({ role: 'system', sysKind: 'info', text: '🗜️ 当前对话轮数较少，暂无需压缩。' })
    } else {
      sessionTokenEstimate.value = res.tokensAfter || 0
      messages.value.push({
        role: 'system',
        sysKind: 'info',
        text: `✓ 上下文已压缩：~${fmtTokens(res.tokensBefore)} → ~${fmtTokens(res.tokensAfter)} tokens`,
      })
    }
    scrollBottom(true)
  } catch (e: any) {
    messages.value.push({
      role: 'system',
      sysKind: 'error',
      text: `⚠️ 上下文压缩失败：${e?.response?.data?.error || e?.message || '请稍后重试'}`,
    })
    scrollBottom(true)
  } finally {
    compacting.value = false
  }
}

async function stopCurrentTurn() {
  if (!streaming.value || stopping.value) return
  stopping.value = true
  try {
    if (currentSessionId.value) {
      await stopChat(props.agentId, currentSessionId.value).catch(() => {})
    } else {
      // No sessionId yet (cancelled before first done event): abort HTTP stream locally
      abortActiveStream('user-stop')
      const last = messages.value[messages.value.length - 1]
      if (last && last.role === 'assistant') {
        last.text = streamText.value
        last.thinking = streamThinking.value || undefined
        last.stoppedByUser = true
      }
      streaming.value = false
      streamText.value = ''
      streamThinking.value = ''
      streamToolCalls.value = []
    }
  } finally {
    setTimeout(() => { stopping.value = false }, 400)
  }
}

function onGlobalKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && streaming.value && !props.readOnly) {
    e.preventDefault()
    void stopCurrentTurn()
  }
}

function appendModeChip(tag: string) {
  inputText.value = (inputText.value ? inputText.value.trim() + ' ' : '') + tag + ' '
  nextTick(() => {
    const el = inputRef.value
    if (el) {
      el.focus()
      el.setSelectionRange(el.value.length, el.value.length)
      autoGrow()
    }
  })
}
const streaming = ref(false)
watch(streaming, (v) => emit('streaming-change', v))
// #14 fix: track user scroll intention during streaming
const userScrolledUp = ref(false)
const streamText = ref('')
const streamThinking = ref('')
const streamToolCalls = ref<ToolCallEntry[]>([])  // active tool calls during streaming

// P0.4 Abort fence — exposed to session-switch and unmount paths so the
// in-flight HTTP stream can be cancelled cleanly (saves tokens + avoids
// late-arriving events updating the wrong conversation).
interface AbortFence { aborted: boolean; ctrl: AbortController | null }
const activeFence = ref<AbortFence | null>(null)

function abortActiveStream(reason = 'aborted') {
  const f = activeFence.value
  if (!f || f.aborted) return
  f.aborted = true
  try { f.ctrl?.abort() } catch { /* already aborted */ }
  void reason
}

// ── Background task tracking (agent_spawn) ─────────────────────────────────
// Maps toolCallId → background taskId for live status polling (current session)
const spawnedTaskMap = reactive<Map<string, string>>(new Map())
// Tasks re-attached after page reload (no tool call card, just status tracking)
const resumedTasks = ref<Array<{ id: string; label: string; status: string }>>([])
let taskPollTimer: ReturnType<typeof setInterval> | null = null
// Elapsed time ticker — incremented every second while tasks are running
const elapsedTick = ref(0)
let elapsedTimer: ReturnType<typeof setInterval> | null = null

const runningTaskCount = computed(() => {
  let count = 0
  for (const msg of messages.value) {
    for (const tc of msg.toolCalls ?? []) {
      if (tc.taskId && tc.taskStatus && !['done','error','killed'].includes(tc.taskStatus)) count++
    }
  }
  count += resumedTasks.value.filter(t => !['done','error','killed'].includes(t.status)).length
  return count
})
const isDragOver  = ref(false)
let   _dragDepth  = 0  // counter to handle child element drag enter/leave
const copied = ref<number | null>(null)
const previewSrc = ref('')

// Session management — server-side persistent history
// Once set, subsequent requests use sessionId instead of sending full history[]
const currentSessionId = ref<string | undefined>(props.sessionId)
const historyLoading = ref(false)

const msgListRef = ref<HTMLElement>()
const inputRef = ref<HTMLTextAreaElement>()
const dispatchPanelRef = ref<InstanceType<typeof DispatchPanel> | null>(null)

// ── Computed ──────────────────────────────────────────────────────────────
const rootStyle = computed(() => ({
  height: props.height ?? '100%',
  '--bg': props.bgColor ?? 'transparent',
}))

// ── Helpers ───────────────────────────────────────────────────────────────
// ── System signal detector ─────────────────────────────────────────────────
// Coordinator 模式下，后端会把 <task-notification> XML 以 role=user 写入 session，
// 让 LLM 在下一轮感知到子任务完成。但用户不应在聊天界面看到这种内部协议气泡。
// 命中条件：消息文本 trim 后以 <task-notification> 开头。
function isSystemSignalMsg(text: string | undefined): boolean {
  if (!text) return false
  const t = text.trim()
  return t.startsWith('<task-notification>') || t.startsWith('&lt;task-notification&gt;')
}

// isNetworkLayerError — distinguish transport-level failures (recoverable via
// Broadcaster resume) from business errors (LLM returned 400, tool failed, etc).
// We intentionally match only the most unambiguous network patterns to avoid
// auto-retrying actual LLM-side errors.
function isNetworkLayerError(err: string | undefined): boolean {
  if (!err) return false
  const s = err.toLowerCase()
  // Fetch AbortController → typed as AbortError; we never reach here for those.
  // TypeError: Failed to fetch  (connection dropped / offline)
  if (s.includes('failed to fetch')) return true
  if (s.includes('network error')) return true
  if (s.includes('load failed')) return true     // Safari offline
  if (s.includes('err_network_changed')) return true
  if (s.includes('err_internet_disconnected')) return true
  if (s.includes('connection refused')) return true
  if (s.includes('connection reset')) return true
  if (s.includes('socket hang up')) return true
  // HTTP-layer transient: 502/503/504 returned by reverse proxy or LB during restart
  if (/\b50[234]\b/.test(err)) return true
  return false
}

// Maximum reconnect attempts per sendSessionId, then give up and show error.
const MAX_SSE_RECONNECTS = 3
const sseReconnectCount = new Map<string, number>()

// appendReconnectNotice — show a transient info system bubble informing the
// user the connection was interrupted and is being restored. Later events from
// the resumed stream will continue to fill the same assistant bubble.
function appendReconnectNotice() {
  // Avoid spamming notices if multiple disconnect events fire in a row.
  const last = messages.value[messages.value.length - 1]
  if (last && last.role === 'system' && last.sysKind === 'info' && last.text.includes('重新连接')) {
    return
  }
  messages.value.push({
    role: 'system',
    text: '🔄 连接中断，正在尝试重新连接…',
    sysKind: 'info',
  })
}

// reconnectAndResume — re-subscribe to the session Broadcaster and continue
// routing events into the *same* existing assistant bubble (by msgIdx).
// Uses exponential backoff: 1s / 3s / 7s. Gives up after MAX_SSE_RECONNECTS.
function reconnectAndResume(sessionId: string, msgIdx: number, sendSessionId: string) {
  const attempts = (sseReconnectCount.get(sendSessionId) || 0) + 1
  sseReconnectCount.set(sendSessionId, attempts)

  if (attempts > MAX_SSE_RECONNECTS) {
    const cur = messages.value[msgIdx]
    if (cur) {
      cur.truncatedByError = true
      messages.value.push({
        role: 'system',
        text: `⚠️ 连接多次中断 (${MAX_SSE_RECONNECTS} 次后放弃)，可重新发送消息继续。`,
        sysKind: 'error',
      })
    }
    streaming.value = false
    streamText.value = ''
    streamThinking.value = ''
    streamToolCalls.value = []
    return
  }

  const backoffMs = [1000, 3000, 7000][attempts - 1] || 7000
  setTimeout(() => {
    // User may have switched session while waiting → abort
    if (currentSessionId.value !== sendSessionId) {
      streaming.value = false
      return
    }
    resumeSSE(props.agentId, sessionId, (ev: any) => {
      // Session-switch guard
      if (currentSessionId.value !== sendSessionId) {
        streaming.value = false
        return
      }
      switch (ev.type) {
        case 'idle':
          // Server has no active worker for this session — it finished while
          // we were offline. Treat as silent success; no error surfaced.
          streaming.value = false
          streamText.value = ''
          streamThinking.value = ''
          streamToolCalls.value = []
          // Remove any stray reconnect-info bubble
          const lastA = messages.value[messages.value.length - 1]
          if (lastA?.role === 'system' && lastA.sysKind === 'info') {
            messages.value.pop()
          }
          sseReconnectCount.delete(sendSessionId)
          break
        case 'text_delta':
          streamText.value += ev.text
          scrollBottom()
          break
        case 'thinking_delta':
          streamThinking.value += ev.text
          scrollBottom()
          break
        case 'tool_call':
        case 'tool_result':
          // Resume path: fold into streamToolCalls same as initial path
          if (ev.type === 'tool_call') {
            streamToolCalls.value.push({
              id: ev.tool_call_id || ev.id,
              name: ev.name || '',
              input: ev.input || '',
              result: '',
              status: 'running' as const,
              _expanded: false,
            })
          } else {
            const tc = streamToolCalls.value.find((t: any) => t.id === (ev.tool_call_id || ev.id))
            if (tc) {
              tc.result = ev.result || ''
              tc.status = 'done'
            }
          }
          scrollBottom()
          break
        case 'done':
        case 'error': {
          // Flush into the existing assistant bubble
          const cur = messages.value[msgIdx]
          if (cur) {
            cur.text = streamText.value
            cur.thinking = streamThinking.value || undefined
            if (ev.type === 'error') {
              if (isNetworkLayerError(ev.error)) {
                // Still flaky — retry
                appendReconnectNotice()
                reconnectAndResume(sessionId, msgIdx, sendSessionId)
                return
              }
              cur.truncatedByError = true
              messages.value.push({
                role: 'system',
                text: formatErrorMessage(ev.error || '未知错误'),
                sysKind: 'error',
              })
            }
          }
          streaming.value = false
          streamText.value = ''
          streamThinking.value = ''
          streamToolCalls.value = []
          sseReconnectCount.delete(sendSessionId)
          scrollBottom(true)
          break
        }
      }
    })
  }, backoffMs)
}

// formatErrorMessage — turn a raw LLM/runner error string into a user-facing
// system bubble. Collapses HTTP status codes to intuitive Chinese phrases,
// trims overly long provider traces, and strips tool-call noise.
// Keep it concise: the user is already looking at the partial answer above.
function formatErrorMessage(raw: string): string {
  const s = (raw || '').trim()
  if (!s) return '请求失败'
  const lower = s.toLowerCase()
  if (lower.includes('429') || lower.includes('rate limit') || lower.includes('too many requests')) {
    return '⚠️ 模型请求频率受限 (429)。请稍等片刻再试。'
  }
  if (lower.includes('401') || lower.includes('unauthorized') || lower.includes('invalid api key')) {
    return '⚠️ Provider 认证失败 — 请在「模型」页检查对应 API Key。'
  }
  if (lower.includes('503') || lower.includes('502') || lower.includes('bad gateway') || lower.includes('service unavailable')) {
    return '⚠️ 模型服务暂时不可用 (Provider 端临时故障)。可稍后重试。'
  }
  if (lower.includes('timeout') || lower.includes('deadline exceeded') || lower.includes('timed out')) {
    return '⚠️ 请求超时 — 网络或模型响应过慢。稍后重试即可。'
  }
  if (lower.includes('context length') || lower.includes('context_length_exceeded') || lower.includes('maximum context')) {
    return '⚠️ 对话已超出模型上下文长度，请开启新会话或在设置里启用压缩。'
  }
  if (lower.includes('content filter') || lower.includes('safety') || lower.includes('content_policy')) {
    return '⚠️ 内容被 Provider 安全策略拦截。请调整问法后重试。'
  }
  // Fallback: show the raw message but cap it to 240 chars to avoid a wall-of-text.
  const trimmed = s.length > 240 ? s.slice(0, 240) + '…' : s
  return `⚠️ 请求失败：${trimmed}`
}

// ── agent_spawn task polling ────────────────────────────────────────────────

function fmtElapsed(startMs: number): string {
  // depend on elapsedTick so Vue re-renders every second
  void elapsedTick.value
  const s = Math.floor((Date.now() - startMs) / 1000)
  if (s < 60) return `${s}s`
  return `${Math.floor(s / 60)}m${s % 60}s`
}

function startTaskPolling() {
  if (taskPollTimer) return
  taskPollTimer = setInterval(pollTasks, 3000)
  if (!elapsedTimer) {
    elapsedTimer = setInterval(() => { elapsedTick.value++ }, 1000)
  }
}

async function pollTasks() {
  const allIdle = spawnedTaskMap.size === 0 &&
    resumedTasks.value.every(t => ['done','error','killed'].includes(t.status))
  if (allIdle) {
    if (taskPollTimer) { clearInterval(taskPollTimer); taskPollTimer = null }
    return
  }
  // Poll tool-call-linked tasks
  const doneIds: string[] = []
  let spawnedJustCompleted = false
  for (const [tcId, taskId] of spawnedTaskMap) {
    try {
      const res = await tasksApi.get(taskId)
      const info = res.data
      for (const msg of messages.value) {
        const tc = msg.toolCalls?.find(t => t.id === tcId)
        if (tc) {
          const wasRunning = !['done','error','killed'].includes(tc.taskStatus ?? '')
          const prevStatus = tc.taskStatus
          tc.taskStatus = info.status as ToolCallEntry['taskStatus']
          // Record when task first becomes running
          if (info.status === 'running' && prevStatus !== 'running' && !tc.taskStartedAt) {
            tc.taskStartedAt = Date.now()
          }
          if (['done','error','killed'].includes(info.status)) {
            doneIds.push(tcId)
            if (wasRunning) spawnedJustCompleted = true
          }
        }
      }
    } catch { doneIds.push(tcId); spawnedJustCompleted = true }
  }
  for (const id of doneIds) spawnedTaskMap.delete(id)

  // Poll resumed tasks (page-reload re-attached)
  let anyJustCompleted = false
  for (const rt of resumedTasks.value) {
    if (['done','error','killed'].includes(rt.status)) continue
    try {
      const res = await tasksApi.get(rt.id)
      const prevStatus = rt.status
      rt.status = res.data.status
      if (['done','error','killed'].includes(rt.status) && prevStatus !== rt.status) {
        anyJustCompleted = true
      }
    } catch { rt.status = 'error'; anyJustCompleted = true }
  }

  const stillRunning = spawnedTaskMap.size > 0 ||
    resumedTasks.value.some(t => !['done','error','killed'].includes(t.status))
  if (!stillRunning && taskPollTimer) {
    clearInterval(taskPollTimer); taskPollTimer = null
  }
  if (!stillRunning && elapsedTimer) {
    clearInterval(elapsedTimer); elapsedTimer = null
  }

  // When any task just completed, reload session messages to pick up the [后台任务完成] notification
  if ((anyJustCompleted || spawnedJustCompleted) && currentSessionId.value && !streaming.value) {
    const sid = currentSessionId.value
    setTimeout(async () => {
      if (streaming.value) return          // don't overwrite mid-stream
      if (currentSessionId.value !== sid) return // stale
      try {
        const res = await sessionsApi.get(props.agentId, sid)
        if (streaming.value) return        // streaming may have started while awaiting
        if (currentSessionId.value !== sid) return
        const parsed = res.data.messages ?? []
        const loaded: ChatMsg[] = []
        if (parsed.some((m: any) => m.isCompact || m.role === 'compaction')) {
          loaded.push({ role: 'system', text: '更早的内容已压缩' })
        }
        for (const m of parsed) {
          if (m.role === 'compaction') continue
          if ((m.text?.trim() || (m.toolCalls && m.toolCalls.length > 0)) && !isSystemSignalMsg(m.text)) loaded.push({ role: m.role as 'user' | 'assistant', text: m.text, toolCalls: m.toolCalls?.map((tc: any) => ({ id: tc.id, name: tc.name, input: tc.input, result: tc.result, status: 'done' as const, _expanded: false, ...processToolResult(tc.result ?? '') })) })
        }
        messages.value = loaded
        scrollBottom()
        // After reload, trigger LLM to summarize the completed task result
        await nextTick()
        if (!streaming.value && currentSessionId.value === sid) {
          await sendContinueAfterSpawn()
        }
      } catch {}
    }, 1500) // small delay to let server write the notification first
  }
}

// Trigger LLM to report back on just-completed background task
async function sendContinueAfterSpawn() {
  if (streaming.value || !currentSessionId.value) return
  // Check last assistant message — if it already looks like a completion report, skip
  const lastMsg = [...messages.value].reverse().find(m => m.role === 'assistant')
  if (lastMsg?.text && (
    lastMsg.text.includes('任务完成') ||
    lastMsg.text.includes('已完成') ||
    lastMsg.text.includes('执行完毕') ||
    lastMsg.text.includes('完成了')
  )) return
  // Use runChat in silent mode (no user bubble) with a hidden continue prompt
  runChat('派遣的后台任务已完成，请根据任务结果向我汇报。', [], true)
}

onUnmounted(() => {
  if (taskPollTimer) { clearInterval(taskPollTimer); taskPollTimer = null }
  if (elapsedTimer) { clearInterval(elapsedTimer); elapsedTimer = null }
  if (approvalClock) { clearInterval(approvalClock); approvalClock = null }
  window.removeEventListener('keydown', onGlobalKeydown)
  // P0.4 Abort fence — tear down in-flight SSE on unmount
  abortActiveStream('unmount')
})

// After page reload, re-attach any still-running tasks spawned in this session
async function reattachSessionTasks(sessionId: string) {
  try {
    const res = await tasksApi.list({ sessionId })
    const all = (res.data as any[])
    const active = all.filter(t => !['done','error','killed'].includes(t.status))
    const justDone = all.filter(t => ['done','error','killed'].includes(t.status))

    // If some tasks already completed but we don't have their notifications yet
    // (e.g. page was closed while subagent was running), do a reload to catch up.
    if (justDone.length > 0) {
      setTimeout(async () => {
        if (streaming.value) return          // don't overwrite mid-stream
        if (currentSessionId.value !== sessionId) return
        try {
          const r = await sessionsApi.get(props.agentId, sessionId)
          if (streaming.value) return        // streaming may have started while awaiting
          if (currentSessionId.value !== sessionId) return
          const parsed = r.data.messages ?? []
          const loaded: ChatMsg[] = []
          if (parsed.some((m: any) => m.isCompact || m.role === 'compaction')) {
            loaded.push({ role: 'system', text: '更早的内容已压缩' })
          }
          for (const m of parsed) {
            if (m.role === 'compaction') continue
            if ((m.text?.trim() || (m.toolCalls && m.toolCalls.length > 0)) && !isSystemSignalMsg(m.text)) loaded.push({ role: m.role as 'user' | 'assistant', text: m.text, toolCalls: m.toolCalls?.map((tc: any) => ({ id: tc.id, name: tc.name, input: tc.input, result: tc.result, status: 'done' as const, _expanded: false, ...processToolResult(tc.result ?? '') })) })
          }
          messages.value = loaded
          scrollBottom()
        } catch {}
      }, 500)
    }

    if (active.length === 0) return
    resumedTasks.value = active.map(t => ({
      id: t.id,
      label: t.label || t.id.slice(0, 8),
      status: t.status,
    }))
    startTaskPolling()
  } catch { /* ignore */ }
}

function scrollBottom(force = false) {
  nextTick(() => {
    if (!msgListRef.value) return
    // #14 fix: if user scrolled up during streaming, don't force scroll down
    if (!force && userScrolledUp.value) return
    msgListRef.value.scrollTop = msgListRef.value.scrollHeight
  })
}

// #14 fix: detect user scroll during streaming
function onMsgListScroll() {
  if (!msgListRef.value || !streaming.value) return
  const el = msgListRef.value
  const distFromBottom = el.scrollHeight - el.scrollTop - el.clientHeight
  userScrolledUp.value = distFromBottom > 80
}

function autoGrow() {
  if (!inputRef.value) return
  inputRef.value.style.height = 'auto'
  const maxH = 200
  const newH = Math.min(inputRef.value.scrollHeight, maxH)
  inputRef.value.style.height = newH + 'px'
  inputRef.value.style.overflowY = inputRef.value.scrollHeight > maxH ? 'auto' : 'hidden'
}

function fillInput(text: string) {
  inputText.value = text
  nextTick(() => inputRef.value?.focus())
}

function fmtJson(raw: string) {
  try { return JSON.stringify(JSON.parse(raw), null, 2) } catch { return raw }
}

function copyMsg(text: string) {
  navigator.clipboard?.writeText(text)
  const idx = messages.value.findIndex(m => m.text === text)
  copied.value = idx
  setTimeout(() => { copied.value = null }, 1500)
}

function retryMsg(idx: number) {
  for (let i = idx - 1; i >= 0; i--) {
    const m = messages.value[i]
    if (m && m.role === 'user') {
      const text = m.text
      const imgs = m.images ?? []
      messages.value.splice(i, messages.value.length - i)
      runChat(text, imgs)
      return
    }
  }
}

function previewImg(src: string) { previewSrc.value = src }

// ── F-03: 工具调用全量审计 drawer ─────────────────────────────────────
const toolAuditDrawerOpen = ref(false)
const toolAuditDrawerLoading = ref(false)
const toolAuditDrawerError = ref('')
const toolAuditDrawerData = ref<any>(null)

const toolAuditDrawerTitle = computed(() => {
  const tc = toolAuditDrawerData.value
  if (!tc) return '工具调用详情'
  return `🔍 ${tc.name}（${tc.durationMs ?? 0} ms）`
})

async function openToolAuditDrawer(tc: ToolCallEntry) {
  if (!tc.id) return
  toolAuditDrawerOpen.value = true
  toolAuditDrawerLoading.value = true
  toolAuditDrawerError.value = ''
  toolAuditDrawerData.value = null
  try {
    const token = localStorage.getItem('aipanel_token') || ''
    const resp = await fetch(apiURL(`/agents/${encodeURIComponent(props.agentId)}/tool-audit/${encodeURIComponent(tc.id)}`), {
      headers: { 'Authorization': `Bearer ${token}` },
    })
    if (!resp.ok) {
      const j = await resp.json().catch(() => ({}))
      toolAuditDrawerError.value = j.error || `HTTP ${resp.status}`
    } else {
      toolAuditDrawerData.value = await resp.json()
    }
  } catch (e: any) {
    toolAuditDrawerError.value = e?.message || '请求失败'
  } finally {
    toolAuditDrawerLoading.value = false
  }
}

function formatAuditValue(v: any): string {
  if (v == null) return '(空)'
  if (typeof v === 'string') return v
  try { return JSON.stringify(v, null, 2) } catch { return String(v) }
}

async function copyToClipboard(s: string) {
  try {
    await navigator.clipboard.writeText(s)
  } catch {
    // ignore — older browsers
  }
}

// processToolResult detects special markers in a tool result string and returns
// extra fields to merge into the ToolCall object (mediaUrl, fileCard).
// Used both during streaming and when loading history.
function processToolResult(result: string): { mediaUrl?: string; fileCard?: { url: string; name: string; size: string } } {
  const extra: { mediaUrl?: string; fileCard?: { url: string; name: string; size: string } } = {}
  if (!result) return extra
  const mediaMatch = result.match(/\[media_url:([^\]]+)\]/)
  if (mediaMatch && mediaMatch[1]) {
    extra.mediaUrl = mediaMatch[1]
  }
  const fileCardMatch = result.match(/\[file_card:([^|]+)\|([^|]+)\|([^\]]+)\]/)
  if (fileCardMatch && fileCardMatch[1] && fileCardMatch[2] && fileCardMatch[3]) {
    extra.fileCard = { url: fileCardMatch[1], name: fileCardMatch[2], size: fileCardMatch[3] }
  }
  return extra
}

// ── Markdown renderer (lightweight) ──────────────────────────────────────
/**
 * 过滤 skill-studio action JSON 块，避免原始协议 JSON 显示给用户。
 * 匹配 ```json {...} ``` 和裸 JSON 对象（action: edit_file / fill_skill）。
 */
function filterActionBlocks(text: string): string {
  // Remove ```json...``` blocks with action keys
  text = text.replace(/```(?:json)?\s*\{[^`]*?"action"\s*:\s*"(?:edit_file|fill_skill)"[^`]*?\}\s*```/gs, '')
  // Remove bare JSON objects with action keys (allow multi-line)
  text = text.replace(/\{\s*"action"\s*:\s*"(?:edit_file|fill_skill)"[\s\S]*?\n?\}/g, '')
  return text.trim()
}

// 极简 syntax highlight：只做通用关键字/字符串/数字/注释染色，不依赖第三方库
function highlightCode(code: string, lang: string): string {
  const l = (lang || '').toLowerCase()
  // 先转义 HTML（code 已经是 escape 后的字符串，但为保险再做一次 <>&）
  let src = code

  // 通用 token：字符串 / 数字 / 注释 / 关键字
  const keywordsByLang: Record<string, string[]> = {
    js: ['const','let','var','function','return','if','else','for','while','class','new','async','await','import','export','from','default','try','catch','finally','throw','typeof','instanceof','this','null','true','false','undefined'],
    ts: ['const','let','var','function','return','if','else','for','while','class','new','async','await','import','export','from','default','try','catch','finally','throw','typeof','instanceof','this','null','true','false','undefined','interface','type','enum','as','readonly','public','private','protected'],
    go: ['func','package','import','var','const','type','struct','interface','return','if','else','for','range','switch','case','default','break','continue','go','defer','chan','map','true','false','nil'],
    py: ['def','class','import','from','return','if','elif','else','for','while','try','except','finally','raise','with','as','lambda','None','True','False','and','or','not','in','is','pass','yield','async','await','self'],
    sh: ['if','then','else','elif','fi','for','do','done','while','case','esac','function','return','export','echo','cd','ls','pwd','local','readonly'],
    bash: ['if','then','else','elif','fi','for','do','done','while','case','esac','function','return','export','echo','cd','ls','pwd','local','readonly'],
    rust: ['fn','let','mut','pub','use','mod','struct','enum','impl','trait','match','if','else','for','while','loop','return','self','Self','true','false','as'],
    json: [],
  }
  const base = l.split('-')[0] || ''
  const kwList = keywordsByLang[l] || (base ? keywordsByLang[base] : undefined) || []

  // 注意顺序：先注释 → 字符串 → 数字 → 关键字（避免关键字替换破坏字符串）
  // 注释: // ...\n  |  # ...\n  |  /* ... */
  src = src.replace(/(\/\/[^\n]*|#[^\n]*|\/\*[\s\S]*?\*\/)/g, '<span class="tok-c">$1</span>')
  // 字符串: "..." / '...' / `...`  (避免跨越已经高亮的 span)
  src = src.replace(/("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|`(?:\\.|[^`\\])*`)/g, '<span class="tok-s">$1</span>')
  // 数字
  src = src.replace(/\b(\d+\.?\d*)\b/g, '<span class="tok-n">$1</span>')
  // 关键字
  if (kwList.length) {
    const re = new RegExp('\\b(' + kwList.join('|') + ')\\b', 'g')
    src = src.replace(re, '<span class="tok-k">$1</span>')
  }
  return src
}

function renderMd(text: string): string {
  if (!text) return ''
  // In skill-studio, hide protocol JSON from the user — actions are handled silently
  if (props.scenario === 'skill-studio') text = filterActionBlocks(text)

  // 1. 预抽取代码块（避免内层 markdown 干扰，带一键复制按钮）
  const codeBlocks: string[] = []
  let html = text
    .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
    .replace(/```(\w*)\n([\s\S]*?)```/g, (_, lang, code) => {
      const highlighted = highlightCode(code, lang)
      const langLabel = lang || 'text'
      const header = `<div class="code-header"><span class="code-lang">${langLabel}</span><button type="button" class="code-copy-btn">复制</button></div>`
      const i = codeBlocks.length
      codeBlocks.push(`<div class="code-wrap${lang ? ' lang-' + lang : ''}">${header}<pre class="code-block"><code>${highlighted}</code></pre></div>`)
      return `\x00CODEBLOCK${i}\x00`
    })

  // 2. 表格（GFM 样式）: 先用多行正则识别 |a|b| + |---|---| + 数据行
  html = html.replace(/(^\|[^\n]+\|\n\|[\s\-:|]+\|\n(?:\|[^\n]*\|\n?)+)/gm, (block) => {
    const lines = block.trim().split('\n')
    if (lines.length < 2) return block
    const parseRow = (line: string) => line.replace(/^\||\|$/g, '').split('|').map(c => c.trim())
    const headers = parseRow(lines[0]!)
    const rows = lines.slice(2).map(parseRow)
    const thead = '<tr>' + headers.map(h => `<th>${h}</th>`).join('') + '</tr>'
    const tbody = rows.map(r => '<tr>' + r.map(c => `<td>${c}</td>`).join('') + '</tr>').join('')
    return `<div class="md-table-wrap"><table class="md-table"><thead>${thead}</thead><tbody>${tbody}</tbody></table></div>`
  })

  // 3. 标题 / 引用块 / 列表 / 行内元素
  html = html
    // 引用块 (> ...)
    .replace(/^&gt; (.+)$/gm, '<blockquote>$1</blockquote>')
    // 合并相邻 blockquote
    .replace(/(<\/blockquote>\n<blockquote>)/g, '<br>')
    // Inline code
    .replace(/`([^`\n]+)`/g, '<code class="inline-code">$1</code>')
    // Bold
    .replace(/\*\*([^*\n]+)\*\*/g, '<strong>$1</strong>')
    // Italic (避开 bold 的 **)
    .replace(/(^|[^*])\*([^*\n]+)\*(?!\*)/g, '$1<em>$2</em>')
    // Links
    .replace(/\[(.+?)\]\((https?:\/\/[^\)]+)\)/g, '<a href="$2" target="_blank" rel="noopener">$1</a>')
    // Headings
    .replace(/^###### (.+)$/gm, '<h4 class="md-h6">$1</h4>')
    .replace(/^##### (.+)$/gm, '<h4 class="md-h5">$1</h4>')
    .replace(/^#### (.+)$/gm, '<h4>$1</h4>')
    .replace(/^### (.+)$/gm, '<h3>$1</h3>')
    .replace(/^## (.+)$/gm, '<h2>$1</h2>')
    .replace(/^# (.+)$/gm, '<h1>$1</h1>')
    // 水平线
    .replace(/^---+$/gm, '<hr />')
    // 有序列表
    .replace(/^(\d+)\. (.+)$/gm, '<li data-ol="1">$2</li>')
    // 无序列表
    .replace(/^[-*] (.+)$/gm, '<li>$1</li>')
    // 将连续 li 包起来（区分有序/无序）
    .replace(/(<li data-ol="1">[\s\S]*?<\/li>)(?=\n?(?!<li data-ol="1">))/g, (m) => `<ol>${m.replace(/ data-ol="1"/g, '')}</ol>`)
    .replace(/(<li>(?:(?!data-ol="1").)*?<\/li>(?:\n<li>(?:(?!data-ol="1").)*?<\/li>)*)/g, (m) => `<ul>${m}</ul>`)
    // 普通换行 → <br>
    .replace(/([^>\n])\n([^<\n])/g, '$1<br>$2')

  // 4. 恢复代码块
  html = html.replace(/\x00CODEBLOCK(\d+)\x00/g, (_, i) => codeBlocks[parseInt(i)] || '')
  return html
}

// ── Apply data extractor (robust, multi-strategy) ────────────────────────
/**
 * Returns precomputed applyData from msg, OR tries to extract a JSON object
 * from the message text using multiple fallback strategies.
 * Returns null if nothing parseable found, or if not applyable mode.
 */
/**
 * 从 AI 回复中提取选项行，变成 quick-reply chips。
 * 检测模式：以 emoji 开头 + 空格 + 中文描述 的行（如 "🎙 想要更偏向英超"）
 */
function extractOptions(text: string): string[] {
  const lines = text.split('\n')
  const opts: string[] = []
  const emojiLineRe = /^([🎙😄🌐🛎📚🎨💼🤖⚽🎯✅❌🔥💡🎁🚀🌟💎🎪🎭🎬🎤]|[\u{1F300}-\u{1FFFF}]|[\u{2600}-\u{27BF}])\s+(.{4,40})/u
  for (const line of lines) {
    const trimmed = line.replace(/^[-*•]\s*/, '').trim()
    const m = trimmed.match(emojiLineRe)
    if (m) {
      // 去掉末尾标点
      const opt = trimmed.replace(/[：:。，,]$/, '').trim()
      if (opt.length >= 5) opts.push(opt)
    }
  }
  // 最多返回 5 个选项
  return opts.slice(0, 5)
}

/** 判断文本中是否含有 JSON 块（快速检测，不解析） */
function hasJsonBlock(text?: string): boolean {
  if (!text) return false
  return /\{[\s\S]{30,}\}/.test(text) &&
    (text.includes('"name"') || text.includes('"identity"') ||
     text.includes('"soul"') || text.includes('"IDENTITY"') || text.includes('"SOUL"'))
}

/** 用户手动触发解析并 emit apply */
function manualApply(msg: ChatMsg) {
  const data = tryExtractJson(msg.text)
  if (data) {
    // Clear previous apply cards — only show the one being applied
    messages.value.forEach(m => { if (m !== msg && m.applyData) delete m.applyData })
    msg.applyData = data
    nextTick(() => emit('apply', data))
  } else {
    alert('未能从消息中提取到配置 JSON，请手动复制')
  }
}

/**
 * 用括号平衡计数从文本中提取第一个合法 JSON 对象字符串。
 * 比正则更可靠：能正确处理值中含 `}` 的情况。
 */
function extractBalancedJson(text: string, fromIndex = 0): { raw: string; end: number } | null {
  const start = text.indexOf('{', fromIndex)
  if (start === -1) return null
  let depth = 0
  let inStr = false
  let esc = false
  for (let i = start; i < text.length; i++) {
    const c = text[i]!
    if (esc) { esc = false; continue }
    if (c === '\\' && inStr) { esc = true; continue }
    if (c === '"') { inStr = !inStr; continue }
    if (!inStr) {
      if (c === '{') depth++
      else if (c === '}') { depth--; if (depth === 0) return { raw: text.slice(start, i + 1), end: i + 1 } }
    }
  }
  return null
}

function tryExtractJson(text: string): Record<string, string> | null {
  // Strategy 1: all ```(json)? ... ``` fence blocks — try LAST one first (most likely final config)
  const fenceRe = /```(?:json)?\s*\n?([\s\S]*?)```/g
  const fenceBlocks: string[] = []
  let fm: RegExpExecArray | null
  while ((fm = fenceRe.exec(text)) !== null) {
    const inner = (fm[1] ?? '').trim()
    if (inner.startsWith('{')) fenceBlocks.push(inner)
  }
  for (let i = fenceBlocks.length - 1; i >= 0; i--) {
    const raw = fenceBlocks[i]!
    const balanced = extractBalancedJson(raw)
    if (!balanced) continue
    const r = safeParse(balanced.raw) ?? safeParse(escapeJsonNewlines(balanced.raw))
    if (r) return r
  }

  // Strategy 2: balanced brace scan over full text — collect all, try last first
  const candidates: string[] = []
  let pos = 0
  while (pos < text.length) {
    const found = extractBalancedJson(text, pos)
    if (!found) break
    candidates.push(found.raw)
    pos = found.end
  }
  for (let i = candidates.length - 1; i >= 0; i--) {
    const raw = candidates[i]!
    const r = safeParse(raw) ?? safeParse(escapeJsonNewlines(raw))
    if (r) return r
  }
  return null
}

function safeParse(raw: string): Record<string, string> | null {
  try {
    const obj = JSON.parse(raw)
    if (obj && typeof obj === 'object' && !Array.isArray(obj)) {
      // Only return if it has at least one string-valued known field
      const knownKeys = ['name','id','description','identity','soul','IDENTITY','SOUL','NAME','DESCRIPTION']
      if (Object.keys(obj).some(k => knownKeys.includes(k))) return obj
    }
  } catch { /* ignore */ }
  return null
}

function escapeJsonNewlines(raw: string): string {
  // Replace actual newlines inside JSON string values only
  // Split by quote pairs and only escape within strings
  let result = ''
  let inString = false
  let escape = false
  for (let i = 0; i < raw.length; i++) {
    const c = raw[i]!
    if (escape) { result += c; escape = false; continue }
    if (c === '\\' && inString) { result += c; escape = true; continue }
    if (c === '"') { inString = !inString; result += c; continue }
    if (inString && c === '\n') { result += '\\n'; continue }
    if (inString && c === '\r') { result += '\\r'; continue }
    result += c
  }
  return result
}

// ── Tool helpers ──────────────────────────────────────────────────────────
const TOOL_ICONS: Record<string, string> = {
  exec: '⚡', bash: '⚡',
  read: '📖', write: '✏️', edit: '✏️',
  web_search: '🌐', web_fetch: '🌐', browser: '🌐',
  agent_spawn: '🚀', agent_tasks: '📋', agent_kill: '🛑', agent_result: '📊',
  project_read: '📁', project_write: '📁', project_list: '📁', project_create: '📁', project_glob: '📁',
  memory_search: '🧠', memory_get: '🧠',
  image: '🖼️', tts: '🔊', show_image: '🖼️',
  cron: '⏱️',
}
function toolIcon(name: string): string {
  if (name.startsWith('biz__')) return '🏢'
  if (name.startsWith('mcp__')) return '🔌'
  return TOOL_ICONS[name] ?? '⚙️'
}

function parseEditDiff(tc: ToolCallEntry): { path: string; removed: string[]; added: string[] } | null {
  if (tc.name !== 'edit' || !tc.input) return null
  try {
    const inp = JSON.parse(tc.input)
    const oldStr = inp.old_string ?? inp.old_text ?? inp.oldString
    const newStr = inp.new_string ?? inp.new_text ?? inp.newString
    if (typeof oldStr !== 'string' && typeof newStr !== 'string') return null
    const path = inp.file_path ?? inp.path ?? 'file'
    const removed = typeof oldStr === 'string' && oldStr.length ? oldStr.split('\n').slice(0, 40) : []
    const added = typeof newStr === 'string' && newStr.length ? newStr.split('\n').slice(0, 40) : []
    return { path, removed, added }
  } catch {
    return null
  }
}

function onMessagesClick(e: MouseEvent) {
  const btn = (e.target as HTMLElement | null)?.closest?.('.code-copy-btn') as HTMLButtonElement | null
  if (!btn) return
  const wrap = btn.closest('.code-wrap')
  const codeText = wrap?.querySelector('code')?.textContent ?? ''
  if (!codeText) return
  void navigator.clipboard?.writeText(codeText)
  const prev = btn.textContent
  btn.textContent = '已复制 ✓'
  btn.classList.add('copied')
  setTimeout(() => {
    btn.textContent = prev || '复制'
    btn.classList.remove('copied')
  }, 1500)
}

function toolSummary(name: string, rawInput: string): string {
  try {
    const inp = JSON.parse(rawInput)
    if (name === 'exec' || name === 'bash') return (inp.command ?? '').slice(0, 60)
    if (name === 'read') return inp.file_path ?? inp.path ?? ''
    if (name === 'write') return (inp.file_path ?? inp.path ?? '') + (inp.content ? ` (${inp.content.length}B)` : '')
    if (name === 'edit') return inp.file_path ?? inp.path ?? ''
    if (name === 'web_search') return inp.query ?? ''
    if (name === 'web_fetch') return inp.url ?? ''
    if (name === 'agent_spawn') return `→ ${inp.agentId}: ${(inp.task ?? '').slice(0, 40)}`
    if (name === 'project_read') return inp.path ?? ''
    if (name === 'project_write') return inp.path ?? ''
    if (name === 'memory_search') return inp.query ?? ''
    if (name === 'show_image') return (inp.path ?? '').split('/').pop() ?? ''
    if (name.startsWith('biz__') || name.startsWith('mcp__')) {
      const pairs = Object.entries(inp).slice(0, 2).map(([k, v]) => `${k}=${String(v).slice(0, 24)}`)
      return pairs.join(', ')
    }
  } catch {}
  return ''
}

// ── File type helpers ──────────────────────────────────────────────────────
const TEXT_EXTS = new Set([
  'txt','md','markdown','js','ts','jsx','tsx','vue','go','py','rs','java','kt','swift',
  'html','css','scss','less','json','yaml','yml','toml','ini','cfg','env',
  'sh','bash','zsh','fish','ps1','bat','cmd','dockerfile','makefile',
  'sql','graphql','proto','xml','svg','gitignore','gitattributes',
  'csv','tsv','log','conf','properties','r','rb','php',
])

// 二进制文件：上传到 workspace/uploads/，消息里携带路径引用
const BINARY_EXTS = new Set([
  'xlsx','xls','xlsm','xlsb',
  'docx','doc','rtf',
  'pptx','ppt',
  'pdf',
  'zip','tar','gz',
  'mp3','mp4','mov','avi',
])

function isTextFile(name: string): boolean {
  const ext = name.split('.').pop()?.toLowerCase() ?? ''
  return TEXT_EXTS.has(ext)
}

function fileTypeIcon(name: string): string {
  const ext = name.split('.').pop()?.toLowerCase() ?? ''
  const icons: Record<string, string> = {
    js:'🟨', ts:'🔵', vue:'💚', go:'🐹', py:'🐍', rs:'🦀',
    html:'🌐', css:'🎨', json:'📋', md:'📝', sh:'⚡',
    sql:'🗄️', yaml:'⚙️', yml:'⚙️', dockerfile:'🐳',
    csv:'📊', tsv:'📊',
    xlsx:'📗', xls:'📗', xlsm:'📗', xlsb:'📗',
    docx:'📘', doc:'📘', rtf:'📘',
    pptx:'📙', ppt:'📙',
    pdf:'📕',
    zip:'🗜️', tar:'🗜️', gz:'🗜️',
    mp3:'🎵', mp4:'🎬', mov:'🎬', avi:'🎬',
  }
  return icons[ext] ?? '📄'
}

function formatFileSize(bytes: number): string {
  if (bytes < 1024) return `${bytes}B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)}KB`
  return `${(bytes / 1024 / 1024).toFixed(1)}MB`
}

// ── Image handling ────────────────────────────────────────────────────────
function handlePaste(e: ClipboardEvent) {
  const items = e.clipboardData?.items
  if (!items) return
  for (const item of Array.from(items)) {
    if (item.type.startsWith('image/')) {
      e.preventDefault()
      const file = item.getAsFile()
      if (file) readImageFile(file)
    }
  }
}

// Use depth counter to avoid flicker when dragging over child elements
function onDragEnter(e: DragEvent) {
  e.preventDefault()
  _dragDepth++
  isDragOver.value = true
}
function onDragLeave(e: DragEvent) {
  e.preventDefault()
  _dragDepth--
  if (_dragDepth <= 0) {
    _dragDepth = 0
    isDragOver.value = false
  }
}

function isBinaryFile(name: string): boolean {
  const ext = name.split('.').pop()?.toLowerCase() ?? ''
  return BINARY_EXTS.has(ext)
}

function handleGlobalDrop(e: DragEvent) {
  _dragDepth = 0
  isDragOver.value = false
  const files = e.dataTransfer?.files
  if (!files) return
  for (const file of Array.from(files)) {
    if (file.type.startsWith('image/')) {
      readImageFile(file)
    } else if (isTextFile(file.name)) {
      readTextFile(file)
    } else if (isBinaryFile(file.name)) {
      uploadBinaryFile(file)
    }
    // else: truly unsupported, silently ignore
  }
}

function handleFileSelect(e: Event) {
  const files = (e.target as HTMLInputElement).files
  if (!files) return
  for (const file of Array.from(files)) {
    if (file.type.startsWith('image/')) {
      readImageFile(file)
    } else if (isTextFile(file.name)) {
      readTextFile(file)
    } else if (isBinaryFile(file.name)) {
      uploadBinaryFile(file)
    }
  }
  ;(e.target as HTMLInputElement).value = ''
}

function readTextFile(file: File) {
  const reader = new FileReader()
  reader.onload = () => {
    if (typeof reader.result === 'string') {
      pendingFiles.value.push({ name: file.name, content: reader.result, size: file.size })
    }
  }
  reader.readAsText(file, 'utf-8')
}

async function uploadBinaryFile(file: File) {
  const uploadPath = `uploads/${Date.now()}_${file.name}`
  const entry: PendingFile = { name: file.name, content: '', uploadPath, uploading: true, size: file.size }
  pendingFiles.value.push(entry)
  const idx = pendingFiles.value.length - 1

  try {
    const buf = await file.arrayBuffer()
    const bytes = new Uint8Array(buf)
    const token = localStorage.getItem('aipanel_token') || ''

    // Chunk size: 50KB raw bytes → ~67KB base64 JSON — works through any proxy/VPN
    const CHUNK = 50 * 1024
    const total = Math.ceil(bytes.byteLength / CHUNK) || 1

    for (let i = 0; i < total; i++) {
      const slice = bytes.slice(i * CHUNK, (i + 1) * CHUNK)
      // Convert chunk to base64
      let binary = ''
      for (let j = 0; j < slice.length; j++) binary += String.fromCharCode(slice[j]!)
      const b64 = btoa(binary)

      const res = await fetch(
        apiURL(`/agents/${props.agentId}/files/${uploadPath}?chunk=${i}&total=${total}`),
        {
          method: 'PUT',
          headers: { 'Authorization': `Bearer ${token}`, 'Content-Type': 'application/json' },
          body: JSON.stringify({ content: 'base64:' + b64 }),
        }
      )
      if (!res.ok) {
        const text = await res.text().catch(() => '')
        throw new Error(`chunk ${i} failed: HTTP ${res.status} ${text.slice(0, 80)}`)
      }
    }

    pendingFiles.value[idx] = { ...entry, uploading: false }
  } catch (e: any) {
    pendingFiles.value[idx] = { ...entry, uploading: false, uploadError: e.message || '上传失败' }
  }
}

function readImageFile(file: File) {
  const reader = new FileReader()
  reader.onload = () => {
    if (typeof reader.result === 'string') pendingImages.value.push(reader.result)
  }
  reader.readAsDataURL(file)
}

function removeImage(i: number) { pendingImages.value.splice(i, 1) }

// ── Keyboard handling ─────────────────────────────────────────────────────
// Enter = 发送 | Shift+Enter = 换行 | / 菜单 ↑↓ Tab Enter | ↑↓ 历史指令回溯 | IME 组词期间不拦截
function onTextareaKeydown(e: KeyboardEvent) {
  if (e.isComposing || (e as any).keyCode === 229) return

  // 1. 悬浮斜杠指令菜单导航
  if (showSlashMenu.value && filteredSlashCommands.value.length > 0) {
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      slashActiveIdx.value = (slashActiveIdx.value + 1) % filteredSlashCommands.value.length
      return
    }
    if (e.key === 'ArrowUp') {
      e.preventDefault()
      slashActiveIdx.value = (slashActiveIdx.value - 1 + filteredSlashCommands.value.length) % filteredSlashCommands.value.length
      return
    }
    if (e.key === 'Enter' || e.key === 'Tab') {
      e.preventDefault()
      const chosen = filteredSlashCommands.value[slashActiveIdx.value] || filteredSlashCommands.value[0]
      if (chosen) runSlashCommand(chosen)
      return
    }
    if (e.key === 'Escape') {
      e.preventDefault()
      inputText.value = ''
      return
    }
  }

  // 2. 终端风格输入历史回溯（空输入框或正在回溯历史时按 ↑ / ↓）
  if (e.key === 'ArrowUp' && inputHistory.value.length > 0 && (!inputText.value || historyCursor.value !== -1)) {
    const el = inputRef.value
    if (!el || el.selectionStart === 0) {
      e.preventDefault()
      const nextIdx = historyCursor.value === -1 ? inputHistory.value.length - 1 : Math.max(0, historyCursor.value - 1)
      historyCursor.value = nextIdx
      inputText.value = inputHistory.value[nextIdx] || ''
      nextTick(autoGrow)
      return
    }
  }
  if (e.key === 'ArrowDown' && historyCursor.value !== -1) {
    e.preventDefault()
    if (historyCursor.value < inputHistory.value.length - 1) {
      historyCursor.value += 1
      inputText.value = inputHistory.value[historyCursor.value] || ''
    } else {
      historyCursor.value = -1
      inputText.value = ''
    }
    nextTick(autoGrow)
    return
  }

  if (e.key !== 'Enter') return
  // Shift / Ctrl / Meta / Alt + Enter = 允许原生换行行为
  if (e.shiftKey || e.ctrlKey || e.metaKey || e.altKey) return
  e.preventDefault()
  send()
}

// ── Send ──────────────────────────────────────────────────────────────────
function send() {
  // 只读模式：不允许发送（多重保险，模板里输入区本就被隐藏）
  if (props.readOnly) return

  const text = inputText.value.trim()
  // Exact slash command invocation (e.g. typed /compact and clicked Send button)
  if (text.startsWith('/') && !pendingImages.value.length && !pendingFiles.value.length) {
    const exact = slashCommands.find(c => c.cmd === text.toLowerCase())
    if (exact) {
      runSlashCommand(exact)
      return
    }
  }
  const imgs = [...pendingImages.value]
  const files = [...pendingFiles.value]
  if (!text && !imgs.length && !files.length) return
  if (streaming.value) return
  // Don't send if any binary file is still uploading
  if (files.some(f => f.uploading)) return

  if (text) {
    if (inputHistory.value[inputHistory.value.length - 1] !== text) {
      inputHistory.value.push(text)
      if (inputHistory.value.length > 50) inputHistory.value.shift()
    }
    historyCursor.value = -1
  }

  // Build final message text: append file contents as code blocks
  let finalText = text
  if (files.length > 0) {
    const fileBlocks = files.map(f => {
      if (f.uploadPath) {
        // Binary file: include path reference so agent can process it with tools
        const sizeStr = f.size ? ` (${formatFileSize(f.size)})` : ''
        return `\n\n📎 **${f.name}**${sizeStr}\n文件已上传到工作区路径 \`${f.uploadPath}\`，可用 read/exec/bash 工具处理。`
      }
      const ext = f.name.split('.').pop() ?? 'text'
      // Truncate very large text files to avoid token overflow
      const MAX = 80000
      const content = f.content.length > MAX
        ? f.content.slice(0, MAX) + `\n\n…（文件过大，已截断，完整内容共 ${f.content.length} 字符）`
        : f.content
      return `\n\n📎 **${f.name}**\n\`\`\`${ext}\n${content}\n\`\`\``
    }).join('')
    finalText = (text ? text + fileBlocks : fileBlocks.trimStart())
  }

  inputText.value = ''
  pendingImages.value = []
  pendingFiles.value = []
  nextTick(() => {
    if (inputRef.value) { inputRef.value.style.height = 'auto' }
  })

  emit('message', finalText, imgs)
  runChat(finalText, imgs)
}

function runChat(text: string, imgs: string[], silent = false) {
  if (!silent) {
    messages.value.push({ role: 'user', text, images: imgs.length ? imgs : undefined })
    scrollBottom()
  }

  streaming.value = true
  streamText.value = ''
  streamThinking.value = ''
  streamToolCalls.value = []

  // Current assistant message being built
  const assistantMsg: ChatMsg = { role: 'assistant', text: '', toolCalls: [] }
  messages.value.push(assistantMsg)
  if (silent) scrollBottom()
  const msgIdx = messages.value.length - 1

  // Track active tool call
  let activeToolId = ''

  // Session-aware history:
  //   - sessionId exists → server already owns full history; never send history[] to avoid duplication.
  //   - no sessionId    → legacy mode: build client-side history (capped at 20 turns).
  let historyParam: { role: 'user' | 'assistant'; content: string }[] | undefined
  if (currentSessionId.value) {
    historyParam = undefined  // server owns history — explicit, not sent
  } else {
    const historyMsgs = messages.value
      .slice(0, -1)
      .filter(m => (m.role === 'user' || m.role === 'assistant') && m.text)
      .slice(-20)
      .map(m => ({ role: m.role as 'user' | 'assistant', content: m.text }))
    historyParam = historyMsgs.length > 0 ? historyMsgs : undefined
  }

  const params: ChatParams = {
    sessionId: currentSessionId.value,
    context: props.context,
    scenario: props.scenario,
    skillId: props.skillId,
    images: imgs.length ? imgs : undefined,
    history: historyParam,
  }

  // #13 fix: capture session at send time; discard events if session changed
  const sendSessionId: string = currentSessionId.value || ''

  // P0.4 Abort fence: register fence so external paths can stop the stream.
  // If there was a previous active fence (e.g. user sent while one was still
  // closing), abort it first to avoid zombie HTTP streams.
  abortActiveStream('new-send')
  const fence: AbortFence = { aborted: false, ctrl: null }
  activeFence.value = fence
  let compactionBubbleIdx = -1
  fence.ctrl = chatSSE(props.agentId, text, (ev) => {
    // Fence guard — drop anything that lands after abort() was called
    if (fence.aborted) return
    // #13 fix: if user switched session, discard this response
    if (currentSessionId.value !== sendSessionId) {
      fence.aborted = true
      try { fence.ctrl?.abort() } catch { /* already aborted */ }
      streaming.value = false
      return
    }
    switch (ev.type) {
      case 'compaction_start': {
        // P0.6: show a transient info bubble while compaction runs.
        // Insert BEFORE the pending assistant bubble (which is the last item)
        // so it's visible during the streaming phase (template filters the
        // last message when streaming).
        const kb = Math.round((ev.tokens_before || 0) / 1000)
        const insertAt = Math.max(0, messages.value.length - 1)
        messages.value.splice(insertAt, 0, {
          role: 'system',
          sysKind: 'info',
          text: `🗜️ 正在压缩历史上下文 (~${kb}k tokens)…`,
        })
        compactionBubbleIdx = insertAt
        scrollBottom()
        break
      }

      case 'compaction_end': {
        // Update the placeholder bubble with before→after token deltas.
        const msg = compactionBubbleIdx >= 0 ? messages.value[compactionBubbleIdx] : undefined
        if (msg) {
          if (ev.error) {
            msg.text = `⚠️ 历史压缩失败：${ev.error}（本轮对话将使用原始历史）`
            msg.sysKind = 'error'
          } else {
            const kb = Math.round((ev.tokens_before || 0) / 1000)
            const ka = Math.round((ev.tokens_after || 0) / 1000)
            msg.text = `✓ 历史已压缩 ${kb}k → ${ka}k tokens`
          }
        }
        compactionBubbleIdx = -1
        scrollBottom()
        break
      }

      case 'thinking_delta':
        streamThinking.value += ev.text
        scrollBottom()
        break

      case 'text':
      case 'text_delta':
        streamText.value += ev.text
        scrollBottom()
        break

      case 'tool_call': {
        const tc: ToolCallEntry = {
          id: ev.tool_call?.id ?? String(Date.now()),
          name: ev.tool_call?.name ?? 'tool',
          input: ev.tool_call?.input ? JSON.stringify(ev.tool_call.input) : undefined,
          status: 'running',
          _startedAt: Date.now(),
          _expanded: false,
        }
        messages.value[msgIdx]!.toolCalls!.push(tc)
        streamToolCalls.value.push(tc)
        activeToolId = tc.id
        scrollBottom()
        break
      }

      case 'tool_result': {
        // 关键: 按 tool_call_id 精准匹配 (并行 tool 场景下不能靠 activeToolId)
        // 兼容老后端: 如果没给 tool_call_id, 退回到最近的 running 的 tool
        const matchId: string = (ev as any).tool_call_id || activeToolId
        let tc = messages.value[msgIdx]!.toolCalls?.find(t => t.id === matchId)
        if (!tc) {
          // 最后兜底: 找第一个还在 running 的 tool
          tc = messages.value[msgIdx]!.toolCalls?.find(t => t.status === 'running')
        }
        if (tc) {
          tc.result = ev.text
          tc.status = 'done'
          if (tc._startedAt) {
            const ms = Date.now() - tc._startedAt
            tc.duration = ms < 1000 ? `${ms}ms` : `${(ms/1000).toFixed(1)}s`
          }
          // Detect special markers ([media_url:URL], [file_card:URL|NAME|SIZE]) in tool result
          if (ev.text) {
            Object.assign(tc, processToolResult(ev.text))
          }
          // agent_spawn: extract task ID from result and start polling
          if (tc.name === 'agent_spawn' && ev.text) {
            const m = ev.text.match(/任务\s*ID[：:]\s*([a-f0-9-]{8,})/i)
            if (m) {
              tc.taskId = m[1]
              tc.taskStatus = 'pending'
              spawnedTaskMap.set(tc.id, m[1])
              startTaskPolling()
              try {
                const inp = tc.input ? JSON.parse(tc.input) : {}
                const spawnedId = inp.agentId ?? ''
                const spawnedName = inp.agentId ?? ''
                emit('dispatch', spawnedId, spawnedName, '#409eff', m[1])
              } catch {}
            }
          }
          if (tc.name === 'agent_result' && ev.text) {
            const m = ev.text.match(/[a-f0-9]{8}-[a-f0-9]{3,}/i) ?? ev.text.match(/([a-f0-9-]{8,})/i)
            try {
              const inp = tc.input ? JSON.parse(tc.input) : {}
              const tid = inp.taskId ?? inp.task_id ?? inp.id ?? (m ? m[1] : null)
              if (tid) emit('task-handled', tid)
            } catch {}
          }
          // Sync into streamToolCalls
          const stc = streamToolCalls.value.find(t => t.id === tc.id)
          if (stc) { stc.result = tc.result; stc.status = 'done'; stc.duration = tc.duration }
        }
        scrollBottom()
        break
      }

      // ── Token 使用量 & 缓存命中 ─────────────────────────────────────────────
      case 'usage': {
        if (ev.input_tokens != null || ev.output_tokens != null) {
          const cur = messages.value[msgIdx]
          if (cur) {
            cur.tokenUsage = {
              input: ev.input_tokens ?? 0,
              output: ev.output_tokens ?? 0,
              cacheRead: ev.cache_read_tokens ?? 0,
            }
          }
          if (ev.cache_read_tokens > 0) {
            lastCacheHitRate.value = calcCacheRate(ev.input_tokens ?? 0, ev.cache_read_tokens)
          }
        }
        break
      }

      // ── 模型自动故障转移提示（主模型异常 → 备用模型）────────────────────────
      case 'failover': {
        const insertAt = Math.max(0, messages.value.length - 1)
        messages.value.splice(insertAt, 0, {
          role: 'system',
          sysKind: 'info',
          text: `🔁 ${ev.text || '主模型调用异常，已自动切换至备用模型继续处理'}`,
        })
        scrollBottom()
        break
      }

      // ── 派遣面板事件：透传给 DispatchPanel ──────────────────────────────────
      case 'subagent_spawn':
      case 'subagent_report':
      case 'subagent_done':
      case 'subagent_error':
        dispatchPanelRef.value?.handleEvent(ev)
        break

      case 'done':
      case 'cancelled':
      case 'error': {
        // Capture server-side sessionId for subsequent requests
        if ((ev.type === 'done' || ev.type === 'cancelled') && ev.sessionId) {
          const isNew = !currentSessionId.value
          currentSessionId.value = ev.sessionId
          if (isNew) emit('session-change', ev.sessionId)
        }
        if (ev.tokenEstimate) {
          sessionTokenEstimate.value = ev.tokenEstimate
        }
        if (ev.runId) {
          lastRunId.value = ev.runId
        }

        const cur = messages.value[msgIdx]!
        cur.text = streamText.value
        cur.thinking = streamThinking.value || undefined
        if (ev.runId) cur.runId = ev.runId
        if (ev.type === 'cancelled') {
          cur.stoppedByUser = true
          const tc = cur.toolCalls?.find(t => t.status === 'running')
          if (tc) tc.status = 'error'
        }
        // Save token usage from done/cancelled event if available
        if ((ev.type === 'done' || ev.type === 'cancelled') && (ev.input_tokens != null || ev.output_tokens != null)) {
          cur.tokenUsage = {
            input: ev.input_tokens ?? 0,
            output: ev.output_tokens ?? 0,
            cacheRead: ev.cache_read_tokens ?? cur.tokenUsage?.cacheRead ?? 0,
          }
          if (cur.tokenUsage.cacheRead && cur.tokenUsage.cacheRead > 0) {
            lastCacheHitRate.value = calcCacheRate(cur.tokenUsage.input, cur.tokenUsage.cacheRead)
          }
        }

        if (props.applyable) {
          const extracted = tryExtractJson(streamText.value)
          if (extracted) {
            // Clear apply cards from all previous messages — only the latest should show
            messages.value.forEach(m => { if (m !== cur && m.applyData) delete m.applyData })
            cur.applyData = extracted
          }
        }

        // Extract quick-reply options from the response
        const opts = extractOptions(streamText.value)
        if (opts.length >= 2) cur.options = opts

        if (ev.type === 'error') {
          if (ev.error?.includes('no model configured')) {
            // Unique case: the bubble becomes a "please configure model" card,
            // no partial text to preserve because nothing streamed.
            cur.noModelError = true
            cur.text = ''
          } else if (isNetworkLayerError(ev.error) && currentSessionId.value) {
            // P0.2 SSE auto-reconnect:
            // The HTTP stream was cut by network issue (switched WiFi, locked
            // phone, flaky link) but the agent generation is probably still
            // running on the server. Re-subscribe to the same session's
            // Broadcaster instead of giving up.
            console.log('[AiChat] SSE network cut, attempting auto-reconnect…')
            appendReconnectNotice()
            reconnectAndResume(currentSessionId.value, msgIdx, sendSessionId)
            // Do NOT fall through to "streaming = false"; keep UI in streaming
            // state while reconnect is in flight.
            return
          } else {
            // P0.3 Error isolation:
            //   - Keep the already-streamed text in the original assistant bubble
            //   - Mark it as truncated (adds "（因错误中断）" footer)
            //   - Emit an independent system bubble with the actual error
            //   This replaces the old behavior of overwriting the entire assistant
            //   text with "[错误] ...", which destroyed partial answers.
            cur.truncatedByError = true
            messages.value.push({
              role: 'system',
              text: formatErrorMessage(ev.error || '未知错误'),
              sysKind: 'error',
            })
          }
          const tc = cur.toolCalls?.find(t => t.status === 'running')
          if (tc) tc.status = 'error'
        }

        streaming.value = false
        streamText.value = ''
        streamThinking.value = ''
        streamToolCalls.value = []
        userScrolledUp.value = false  // #14 fix: reset on stream end
        // Clear active fence: stream ended naturally, no abort needed
        if (activeFence.value === fence) activeFence.value = null
        emit('response', cur.text)
        scrollBottom(true)  // force scroll to bottom when done
        break
      }
    }
  }, params)
}

// ── Public API (expose for parent use) ───────────────────────────────────
function clearMessages() { messages.value = [] }
function appendMessage(msg: ChatMsg) { messages.value.push(msg); scrollBottom() }

/** Resume an existing session — immediately loads history from server */
async function resumeSession(sessionId: string) {
  // P0.4: abort any in-flight stream from the previous session before
  // loading new history.
  abortActiveStream('session-switch')
  currentSessionId.value = sessionId
  messages.value = []
  historyLoading.value = true
  // Snapshot the sessionId at call time so we can detect stale closures
  const mySessionId = sessionId
  try {
    const res = await sessionsApi.get(props.agentId, sessionId)
    // Guard: user may have switched sessions while waiting for response
    if (currentSessionId.value !== mySessionId) return
    const parsed = res.data.messages ?? []
    const loaded: ChatMsg[] = []
    // Insert a compaction marker if any compaction entry exists
    const hasCompaction = parsed.some(m => m.isCompact || m.role === 'compaction')
    if (hasCompaction) {
      loaded.push({ role: 'system', text: '更早的内容已压缩' })
    }
    for (const m of parsed) {
      if (m.role === 'compaction') continue  // skip raw compaction entries
      if (!m.text?.trim() && !(m.toolCalls?.length)) continue  // skip empty messages
      if (isSystemSignalMsg(m.text)) continue  // skip <task-notification> internal signals
      loaded.push({
        role: m.role as 'user' | 'assistant',
        text: m.text,
        toolCalls: m.toolCalls?.map((tc: any) => ({
          id: tc.id,
          name: tc.name,
          input: tc.input,
          result: tc.result,
          status: 'done' as const,
          _expanded: false,
        })),
      })
    }
    messages.value = loaded
    scrollBottom()
    // Re-attach any still-running background tasks from this session
    reattachSessionTasks(sessionId)
    // Check if a generation is still running in the background → reconnect
    reconnectIfGenerating(sessionId)
  } catch (e: any) {
    // 404 = 新 session，正常情况，直接留空
    if (e?.response?.status === 404) {
      messages.value = []
    } else {
      console.error('[AiChat] resumeSession failed', e)
      messages.value = [{ role: 'system', text: '历史加载失败，继续对话仍可接续' }]
    }
  } finally {
    historyLoading.value = false
  }
}

/**
 * Check if a session has an in-progress generation in the background.
 * If so, attach to the broadcaster and show the streaming response.
 * Called automatically on page load / tab refocus when a sessionId is known.
 */
async function reconnectIfGenerating(sessionId: string) {
  if (streaming.value) return // already streaming

  const status = await getSessionStatus(props.agentId, sessionId)

  // Stale-closure guard: user may have switched sessions while we were waiting for status.
  // If currentSessionId changed, our update would overwrite the wrong session's UI.
  if (currentSessionId.value !== sessionId) return

  if (!status.hasWorker) return // no active worker at all

  if (status.status !== 'generating') {
    // Worker exists but is idle — generation just finished (or just became idle).
    // Reload history once now, then again after a short delay in case the runner
    // saved to disk just as we were checking (race between AppendMessage and IsBusy).
    const doReload = async () => {
      if (streaming.value) return          // don't overwrite mid-stream
      try {
        const res = await sessionsApi.get(props.agentId, sessionId)
        if (streaming.value) return        // streaming may have started while awaiting
        if (currentSessionId.value !== sessionId) return
        const parsed = res.data.messages ?? []
        const loaded: ChatMsg[] = []
        if (parsed.some((m: any) => m.isCompact || m.role === 'compaction')) {
          loaded.push({ role: 'system', text: '更早的内容已压缩' })
        }
        for (const m of parsed) {
          if (m.role === 'compaction') continue
          if ((m.text?.trim() || (m.toolCalls && m.toolCalls.length > 0)) && !isSystemSignalMsg(m.text)) loaded.push({ role: m.role as 'user' | 'assistant', text: m.text, toolCalls: m.toolCalls?.map((tc: any) => ({ id: tc.id, name: tc.name, input: tc.input, result: tc.result, status: 'done' as const, _expanded: false, ...processToolResult(tc.result ?? '') })) })
        }
        messages.value = loaded
        scrollBottom()
      } catch {}
    }
    await doReload()
    // Second reload after 1s — catches the case where the runner saved just after our first reload
    setTimeout(async () => {
      if (streaming.value) return          // don't overwrite mid-stream
      if (currentSessionId.value !== sessionId) return
      await doReload()
    }, 1000)
    return
  }

  // Worker is actively generating — subscribe to live stream.
  // Guard: only proceed if still on the same session
  if (currentSessionId.value !== sessionId) return

  streaming.value = true
  streamText.value = ''
  streamThinking.value = ''
  streamToolCalls.value = []

  const assistantMsg: ChatMsg = { role: 'assistant', text: '', toolCalls: [] }
  messages.value.push(assistantMsg)
  const msgIdx = messages.value.length - 1
  scrollBottom()

  let activeToolId = ''

  const ctrl = resumeSSE(props.agentId, sessionId, (ev: any) => {
    switch (ev.type) {
      case 'idle':
        // Generation already finished before we connected — nothing to do
        messages.value.splice(msgIdx, 1) // remove empty bubble
        streaming.value = false
        break

      case 'thinking_delta':
        streamThinking.value += ev.text
        scrollBottom()
        break

      case 'text':
      case 'text_delta':
        streamText.value += ev.text
        scrollBottom()
        break

      case 'tool_call': {
        const tc: ToolCallEntry = {
          id: ev.tool_call?.id ?? String(Date.now()),
          name: ev.tool_call?.name ?? 'tool',
          input: ev.tool_call?.input ? JSON.stringify(ev.tool_call.input) : undefined,
          status: 'running',
          _startedAt: Date.now(),
          _expanded: false,
        }
        messages.value[msgIdx]!.toolCalls!.push(tc)
        streamToolCalls.value.push(tc)
        activeToolId = tc.id
        scrollBottom()
        break
      }

      case 'tool_result': {
        const matchId: string = (ev as any).tool_call_id || activeToolId
        let tc = messages.value[msgIdx]!.toolCalls?.find(t => t.id === matchId)
        if (!tc) {
          tc = messages.value[msgIdx]!.toolCalls?.find(t => t.status === 'running')
        }
        if (tc) {
          tc.result = ev.text
          tc.status = 'done'
          if (tc._startedAt) {
            const ms = Date.now() - tc._startedAt
            tc.duration = ms < 1000 ? `${ms}ms` : `${(ms/1000).toFixed(1)}s`
          }
          if (ev.text) Object.assign(tc, processToolResult(ev.text))
          const stc = streamToolCalls.value.find(t => t.id === tc.id)
          if (stc) { stc.result = tc.result; stc.status = 'done'; stc.duration = tc.duration; Object.assign(stc, processToolResult(ev.text ?? '')) }
        }
        scrollBottom()
        break
      }

      // ── 派遣面板事件（reconnect 时）────────────────────────────────────────
      case 'subagent_spawn':
      case 'subagent_report':
      case 'subagent_done':
      case 'subagent_error':
        dispatchPanelRef.value?.handleEvent(ev)
        break

      case 'failover': {
        const insertAt = Math.max(0, messages.value.length - 1)
        messages.value.splice(insertAt, 0, {
          role: 'system',
          sysKind: 'info',
          text: `🔁 ${ev.text || '主模型调用异常，已自动切换至备用模型继续处理'}`,
        })
        scrollBottom()
        break
      }

      case 'done':
      case 'cancelled':
      case 'error': {
        if ((ev.type === 'done' || ev.type === 'cancelled') && ev.sessionId) {
          const isNew = !currentSessionId.value
          currentSessionId.value = ev.sessionId
          if (isNew) emit('session-change', ev.sessionId)
        }
        if (ev.tokenEstimate) sessionTokenEstimate.value = ev.tokenEstimate
        if (ev.runId) lastRunId.value = ev.runId
        const cur = messages.value[msgIdx]!
        cur.text = streamText.value
        cur.thinking = streamThinking.value || undefined
        if (ev.runId) cur.runId = ev.runId
        if (ev.type === 'cancelled') cur.stoppedByUser = true
        if (ev.type === 'error') {
          if (ev.error?.includes('no model configured')) {
            cur.noModelError = true
            cur.text = ''
          } else {
            // P0.3 Error isolation (resume path — same logic as above)
            cur.truncatedByError = true
            messages.value.push({
              role: 'system',
              text: formatErrorMessage(ev.error || '未知错误'),
              sysKind: 'error',
            })
          }
        }
        streaming.value = false
        streamText.value = ''
        streamThinking.value = ''
        streamToolCalls.value = []
        scrollBottom()
        break
      }
    }
  })

  // Store abort controller so it can be cancelled if needed
  // (reuse the existing abortCtrl pattern if present, otherwise just store locally)
  onUnmounted(() => ctrl.abort())
}

/** Start a brand new session (clears sessionId + messages) */
function startNewSession() {
  // P0.4: abort any in-flight stream before dropping session context.
  abortActiveStream('new-session')
  currentSessionId.value = undefined
  messages.value = []
  sessionTokenEstimate.value = 0
  lastCacheHitRate.value = 0
  lastRunId.value = ''
}
function sendText(text: string) { fillInput(text); nextTick(send) }

/** 静默发送：只显示 AI 回复，不在聊天中添加用户消息（用于自动触发场景） */
function sendSilent(text: string) { runChat(text, [], true) }

/**
 * 子任务完成回调：注入系统提示气泡，再静默触发主助手流式汇报结果。
 * 若当前正在流式生成，等待本轮结束后再触发，避免被 streaming 守卫拦截。
 */
function continueAfterSpawn(agentName: string, label: string, output: string) {
  const doIt = () => {
    appendMessage({ role: 'system', text: `✅ ${agentName} 完成了任务「${label}」` })
    const prompt = `[系统通知] ${agentName} 已完成你派遣的任务「${label}」，以下是执行结果：\n\n${output}\n\n请基于以上结果，向用户做一个自然的汇报。`
    nextTick(() => runChat(prompt, [], true))
  }

  if (!streaming.value) {
    doIt()
    return
  }
  // 主助手正在回复——等本轮流式结束后再触发
  const stop = watch(streaming, (val) => {
    if (!val) { stop(); doIt() }
  })
}

/**
 * 显式装入一组历史消息并强制滚到底部（用于 AgentDetailView 点击渠道会话时，
 * 把 convlog 数据渲染进 AiChat 的只读气泡流里）。
 */
function loadHistoryMessages(msgs: ChatMsg[]) {
  currentSessionId.value = undefined  // 不启任何 session 订阅
  messages.value = msgs
  streaming.value = false
  streamText.value = ''
  streamThinking.value = ''
  streamToolCalls.value = []
  userScrolledUp.value = false
  nextTick(() => scrollBottom(true))
}

defineExpose({ clearMessages, appendMessage, sendText, sendSilent, fillInput, messages, streaming, currentSessionId, resumeSession, startNewSession, continueAfterSpawn, loadHistoryMessages })

// ── Init ─────────────────────────────────────────────────────────────────
onMounted(() => {
  window.addEventListener('keydown', onGlobalKeydown)
  approvalClock = setInterval(() => { approvalNow.value = Date.now() }, 1000)
  scrollBottom()
  // On page load: if a session is already active, load messages and check ongoing background generation
  if (currentSessionId.value) {
    if (props.initialMessages && props.initialMessages.length > 0) {
      // initialMessages provided externally — skip fetch, just reconnect
      reconnectIfGenerating(currentSessionId.value)
    } else {
      // Load full message history for this session
      resumeSession(currentSessionId.value)
    }
  }
})
</script>

<style scoped>
.ai-chat {
  display: flex;
  flex-direction: column;
  overflow: hidden;
  background: var(--bg, #fafafa);
  container-type: inline-size;
  font-size: 14px;
}

/* ── Messages ── */
.chat-messages {
  flex: 1;
  overflow-y: auto;
  padding: 18px 24px 24px;
  display: flex;
  flex-direction: column;
  gap: 12px;
  scroll-behavior: smooth;
  max-width: 920px;
  width: 100%;
  margin: 0 auto;
  box-sizing: border-box;
}
/* 容器窄时压缩内边距 */
@container (max-width: 600px) {
  .chat-messages { padding: 14px 16px; }
}

.chat-empty {
  margin: auto;
  text-align: center;
  color: #909399;
}
.welcome-msg { font-size: 15px; margin-bottom: 12px; color: #606266; }
.examples { display: flex; flex-wrap: wrap; justify-content: center; gap: 8px; margin-top: 8px; }
.example-chip {
  padding: 6px 14px;
  background: #fff;
  border: 1px solid #dcdfe6;
  border-radius: 16px;
  cursor: pointer;
  color: #409eff;
  transition: all .15s;
  font-size: 13px;
}
.example-chip:hover { background: #ecf5ff; border-color: #409eff; }

/* ── Message rows ── */
.msg-row { display: flex; }
.msg-row.user  { justify-content: flex-end; }
.msg-row.assistant { justify-content: flex-start; }
.msg-row.system { justify-content: center; }
.msg-col { display: flex; flex-direction: column; gap: 6px; max-width: 92%; }
.msg-row.assistant .msg-col { max-width: 100%; width: 100%; }

.msg-system {
  background: #fdf6ec;
  color: #e6a23c;
  border-radius: 6px;
  padding: 4px 12px;
  font-size: 12px;
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

/* P0.3 错误隔离: 错误类系统气泡用柔和红, 区别于普通灰色系统消息(如"更早内容已压缩") */
.msg-system.is-error {
  background: #fef0f0;
  color: #d9534f;
  border: 1px solid #fcdada;
  padding: 6px 12px;
  line-height: 1.5;
  max-width: 640px;
  white-space: pre-wrap;
}
.msg-system .sys-icon {
  font-size: 14px;
  flex-shrink: 0;
}

/* P0.3 主气泡的"因错误中断" 标记 */
.truncated-footer {
  margin-top: 6px;
  font-size: 11px;
  color: #b08968;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  opacity: 0.85;
  font-style: italic;
}
.truncated-footer .el-icon {
  font-size: 12px;
}

/* ── Bubbles (极简风: AI 消息直接铺底, 用户消息浅灰胶囊) ── */
.msg-bubble {
  position: relative;
  padding: 8px 14px;
  line-height: 1.7;
  word-break: break-word;
  font-size: 14px;
}
.msg-bubble.user {
  background: #e8f3ff;
  color: #1e293b;
  border-radius: 14px;
  border-bottom-right-radius: 4px;
  max-width: 72cqi;
}
/* AI 消息: 无气泡背景, 直接贴底, 只保留左右留白 */
.msg-bubble.assistant {
  background: transparent;
  color: #1e293b;
  padding: 2px 0;
  border-radius: 0;
}

/* ── 未配置模型提示卡 ── */
.no-model-card {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding: 4px 2px;
}
.no-model-icon {
  font-size: 28px;
  flex-shrink: 0;
  margin-top: 2px;
}
.no-model-body {
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.no-model-title {
  font-size: 14px;
  font-weight: 600;
  color: #303133;
}
.no-model-desc {
  font-size: 13px;
  color: #606266;
  line-height: 1.5;
}
.no-model-btn {
  display: inline-block;
  margin-top: 4px;
  padding: 6px 14px;
  background: #409eff;
  color: #fff;
  border-radius: 6px;
  font-size: 13px;
  font-weight: 500;
  text-decoration: none;
  align-self: flex-start;
  transition: background .2s;
}
.no-model-btn:hover { background: #337ecc; }

/* ── 未配置模型引导（空态全屏） ── */
.no-model-onboard {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 12px;
  flex: 1;
  padding: 40px 24px;
  text-align: center;
}
.no-model-onboard-icon { font-size: 48px; line-height: 1; }
.no-model-onboard-title {
  font-size: 18px;
  font-weight: 700;
  color: #303133;
}
.no-model-onboard-desc {
  font-size: 14px;
  color: #606266;
  line-height: 1.7;
  max-width: 340px;
}
.no-model-onboard-btn {
  display: inline-block;
  margin-top: 8px;
  padding: 10px 24px;
  background: #409eff;
  color: #fff;
  border-radius: 8px;
  font-size: 14px;
  font-weight: 600;
  text-decoration: none;
  transition: background .2s;
}
.no-model-onboard-btn:hover { background: #337ecc; }

/* narrow containers → full width */
@container (max-width: 480px) {
  .msg-bubble { max-width: 92cqi !important; }
  .msg-col    { max-width: 94%; }
}

/* ── Thinking ── */
.thinking-block {
  background: #f8f9fa;
  border: 1px solid #ececec;
  border-radius: 8px;
  overflow: hidden;
}
.thinking-summary {
  padding: 6px 12px;
  cursor: pointer;
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: #606266;
  user-select: none;
  list-style: none;
}
.thinking-summary::-webkit-details-marker { display: none; }
.thinking-icon { font-size: 14px; vertical-align: -2px; }
.thinking-len  { margin-left: auto; color: #c0c4cc; }
.thinking-content {
  padding: 8px 12px;
  font-size: 12px;
  white-space: pre-wrap;
  color: #606266;
  max-height: 200px;
  overflow-y: auto;
  border-top: 1px solid #f0f0f0;
  margin: 0;
}

/* ── Tool timeline（新设计）── */
.tool-timeline {
  display: flex;
  flex-direction: column;
  gap: 3px;
  max-width: 82%;
  margin-bottom: 4px;
}
.tool-step {
  background: rgba(0, 0, 0, 0.02);
  border: 1px solid transparent;
  border-radius: 6px;
  overflow: hidden;
  cursor: pointer;
  transition: border-color .12s, background .12s;
  user-select: none;
}
.tool-step:hover { border-color: #e2e8f0; background: rgba(0,0,0,0.04); }
.tool-step.running { border-color: #fcd34d; background: #fffbeb; }
.tool-step.done    { /* 默认态，不强调 */ }
.tool-step.done:hover { border-color: #d1fae5; }
.tool-step.error   { border-color: #fca5a5; background: #fff5f5; }

.tool-step-header {
  display: flex;
  align-items: center;
  gap: 7px;
  padding: 5px 10px;
  font-size: 12px;
  min-height: 30px;
}
.tool-step-dot {
  width: 16px;
  height: 16px;
  border-radius: 50%;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 10px;
  font-weight: 700;
  flex-shrink: 0;
  background: #e2e8f0;
  color: #64748b;
}
.tool-step-dot.running { background: #fef3c7; color: #d97706; }
.tool-step-dot.done    { background: #dcfce7; color: #16a34a; }
.tool-step-dot.error   { background: #fee2e2; color: #dc2626; }
.tool-spin { display: inline-block; animation: spin .8s linear infinite; }
.tool-step-icon { font-size: 13px; flex-shrink: 0; }
.tool-step-name { font-family: monospace; font-size: 12px; font-weight: 600; color: #334155; }
.tool-step-summary {
  font-size: 11px;
  color: #64748b;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 300px;
}
.tool-step-flex { flex: 1; }
.tool-step-dur  { font-size: 11px; color: #94a3b8; font-family: monospace; flex-shrink: 0; }

/* ── agent_spawn task badge ── */
.task-badge {
  display: inline-flex; align-items: center; gap: 3px;
  font-size: 11px; padding: 1px 7px; border-radius: 10px;
  font-weight: 600; flex-shrink: 0; white-space: nowrap;
  background: #f1f5f9; color: #64748b;
}
.task-badge.pending  { background: #fef9c3; color: #a16207; animation: badge-breathe 1.8s ease-in-out infinite; }
.task-badge.running  { background: #dbeafe; color: #1d4ed8; animation: badge-breathe 1.2s ease-in-out infinite; }
@keyframes badge-breathe {
  0%, 100% { opacity: 1; }
  50% { opacity: 0.45; }
}
.task-badge.done     { background: #dcfce7; color: #15803d; }
.task-badge.error    { background: #fee2e2; color: #b91c1c; }
.task-badge.killed   { background: #f1f5f9; color: #475569; }
.task-elapsed        { margin-left: 4px; font-size: 11px; opacity: 0.75; font-variant-numeric: tabular-nums; }

/* ── 模型不可用警告条 ── */
.model-unavail-banner {
  display: flex; align-items: center; gap: 8px;
  padding: 10px 16px;
  background: #fef3c7;
  border-bottom: 1px solid #fcd34d;
  font-size: 12.5px; color: #92400e; font-weight: 500;
  flex-shrink: 0;
}
.mub-icon { display: inline-flex; color: #d97706; flex-shrink: 0; }
.mub-action {
  margin-left: auto;
  color: #b45309;
  font-weight: 600;
  text-decoration: none;
  padding: 2px 10px;
  border-radius: 4px;
  background: rgba(255,255,255,0.5);
  border: 1px solid #fcd34d;
  transition: background 0.15s;
  white-space: nowrap;
}
.mub-action:hover { background: #fff; border-color: #f59e0b; }

/* ── Running tasks banner ── */
.running-tasks-banner {
  display: flex; align-items: center; gap: 8px; flex-wrap: wrap;
  padding: 8px 16px; background: #eff6ff; border-bottom: 1px solid #bfdbfe;
  font-size: 12px; color: #1d4ed8; font-weight: 500; flex-shrink: 0;
}
.resumed-list { display: flex; gap: 6px; flex-wrap: wrap; margin-left: 4px; }
.resumed-chip {
  padding: 1px 8px; border-radius: 10px; font-size: 11px; font-weight: 600;
  background: #dbeafe; color: #1d4ed8;
}
.resumed-chip.running { background: #dbeafe; color: #1d4ed8; }
.resumed-chip.pending  { background: #fef9c3; color: #a16207; }
.running-dot {
  width: 8px; height: 8px; border-radius: 50%; background: #3b82f6;
  flex-shrink: 0;
  animation: pulse-dot 1.5s ease-in-out infinite;
}
@keyframes pulse-dot {
  0%, 100% { opacity: 1; transform: scale(1); }
  50% { opacity: 0.5; transform: scale(0.75); }
}
.tool-step-chevron { font-size: 9px; color: #94a3b8; flex-shrink: 0; }

.tool-step-body {
  border-top: 1px solid #e2e8f0;
  padding: 8px 10px;
  cursor: default;
}
.tool-section { margin-bottom: 6px; }
.tool-label  { font-size: 10px; color: #94a3b8; margin-bottom: 3px; text-transform: uppercase; letter-spacing: .5px; font-weight: 600; display: flex; align-items: center; gap: 8px; }
.tool-audit-btn {
  border: 1px solid #d8dadf;
  background: #fff;
  color: #475569;
  padding: 1px 8px;
  border-radius: 10px;
  font-size: 10px;
  cursor: pointer;
  transition: background 0.1s;
}
.tool-audit-btn:hover { background: #f0f3f7; color: #1e293b; }

/* F-03: tool-audit drawer */
.tool-audit-drawer { padding: 4px 12px 24px; }
.ta-meta {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 6px 14px;
  padding: 8px 12px;
  background: #f6f8fa;
  border-radius: 6px;
  margin-bottom: 14px;
  font-size: 12px;
}
.ta-meta strong { color: #1e293b; font-weight: 600; margin-right: 4px; }
.ta-meta code { background: #fff; padding: 1px 4px; border-radius: 3px; font-size: 11px; }
.ta-section { margin-bottom: 16px; }
.ta-label {
  font-size: 11px;
  color: #64748b;
  font-weight: 600;
  margin-bottom: 6px;
  display: flex;
  align-items: center;
  gap: 8px;
}
.ta-label .ta-size { color: #94a3b8; font-weight: normal; margin-left: auto; }
.ta-copy-btn {
  border: 1px solid #d8dadf;
  background: #fff;
  color: #475569;
  padding: 2px 10px;
  border-radius: 10px;
  font-size: 11px;
  cursor: pointer;
}
.ta-copy-btn:hover { background: #f0f3f7; }
.ta-pre {
  background: #1e293b;
  color: #e2e8f0;
  padding: 10px 12px;
  border-radius: 6px;
  font-size: 12px;
  line-height: 1.5;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  white-space: pre-wrap;
  word-break: break-all;
  max-height: 480px;
  overflow: auto;
}
.ta-pre.result { background: #0f1729; }
.tool-pre {
  margin: 0;
  font-size: 11px;
  background: #0f172a;
  color: #94a3b8;
  border-radius: 6px;
  padding: 8px 10px;
  white-space: pre-wrap;
  word-break: break-all;
  max-height: 200px;
  overflow-y: auto;
  font-family: 'Menlo', 'Monaco', monospace;
}
.tool-pre.result { color: #86efac; }
.tool-media-preview { padding: 8px 10px 6px; cursor: default; }
.tool-media-img {
  max-width: 100%; max-height: 400px;
  border-radius: 6px; border: 1px solid #334155;
  cursor: zoom-in; display: block;
  object-fit: contain;
}

/* ── File card (send_file web UI) ── */
.tool-file-card { padding: 8px 10px 6px; }
.tool-file-link {
  display: inline-flex; align-items: center; gap: 8px;
  padding: 8px 14px; border-radius: 8px;
  background: #1e293b; border: 1px solid #334155;
  text-decoration: none; color: #94a3b8;
  font-size: 13px; transition: background 0.15s, border-color 0.15s;
}
.tool-file-link:hover {
  background: #253348; border-color: #4f6b8a; color: #cbd5e1;
}
.tool-file-icon { font-size: 16px; }
.tool-file-name { color: #e2e8f0; font-weight: 500; max-width: 260px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.tool-file-size { color: #64748b; font-size: 12px; }
.tool-file-dl { color: #38bdf8; font-size: 12px; font-weight: 600; margin-left: 4px; }

/* ── Markdown 渲染样式（AI 消息正文） ── */
/* Code block with language badge */
.msg-text :deep(.code-wrap) {
  position: relative;
  margin: 10px 0;
  border-radius: 8px;
  overflow: hidden;
  background: #1e1e2e;
}
.msg-text :deep(.code-lang) {
  position: absolute;
  top: 8px;
  right: 10px;
  font-size: 10.5px;
  color: rgba(205, 214, 244, 0.55);
  font-family: 'Menlo', 'Monaco', monospace;
  text-transform: uppercase;
  letter-spacing: 0.5px;
  user-select: none;
  pointer-events: none;
}
.msg-text :deep(pre.code-block) {
  background: transparent;
  color: #cdd6f4;
  padding: 14px 16px;
  overflow-x: auto;
  font-size: 13px;
  line-height: 1.6;
  margin: 0;
  font-family: 'Menlo', 'Monaco', 'Cascadia Code', 'Consolas', monospace;
}
/* Syntax token colors (与 VSCode one-dark 风接近) */
.msg-text :deep(.tok-k) { color: #c678dd; }   /* keyword — 紫 */
.msg-text :deep(.tok-s) { color: #98c379; }   /* string — 绿 */
.msg-text :deep(.tok-n) { color: #d19a66; }   /* number — 橙 */
.msg-text :deep(.tok-c) { color: #7f848e; font-style: italic; } /* comment — 灰 */

.msg-text :deep(.inline-code) {
  background: rgba(0, 0, 0, .06);
  padding: 1.5px 6px;
  border-radius: 4px;
  font-family: 'Menlo', 'Monaco', 'Consolas', monospace;
  font-size: 0.88em;
  color: #c7254e;
}
.msg-bubble.user .msg-text :deep(.inline-code) {
  background: rgba(30, 58, 138, 0.1);
  color: #1e3a8a;
}

/* Tables */
.msg-text :deep(.md-table-wrap) {
  overflow-x: auto;
  margin: 10px 0;
  border-radius: 6px;
  border: 1px solid #ececec;
}
.msg-text :deep(.md-table) {
  width: 100%;
  border-collapse: collapse;
  font-size: 13px;
}
.msg-text :deep(.md-table th) {
  background: #f8fafc;
  color: #334155;
  font-weight: 600;
  text-align: left;
  padding: 8px 12px;
  border-bottom: 1px solid #e2e8f0;
}
.msg-text :deep(.md-table td) {
  padding: 7px 12px;
  border-bottom: 1px solid #f1f5f9;
  color: #475569;
}
.msg-text :deep(.md-table tr:nth-child(even) td) { background: #fafbfc; }
.msg-text :deep(.md-table tr:last-child td) { border-bottom: none; }

/* Blockquote */
.msg-text :deep(blockquote) {
  border-left: 3px solid #c7d2fe;
  padding: 4px 12px;
  margin: 8px 0;
  color: #64748b;
  background: #f8fafc;
  border-radius: 0 6px 6px 0;
  font-style: italic;
}

/* Headings */
.msg-text :deep(h1) { font-size: 1.4em; margin: 16px 0 8px; font-weight: 700; color: #1e293b; }
.msg-text :deep(h2) { font-size: 1.2em; margin: 14px 0 6px; font-weight: 700; color: #1e293b; }
.msg-text :deep(h3) { font-size: 1.08em; margin: 12px 0 4px; font-weight: 600; color: #334155; }
.msg-text :deep(h4) { font-size: 1em;    margin: 10px 0 4px; font-weight: 600; color: #475569; }

/* Lists */
.msg-text :deep(ul),
.msg-text :deep(ol) { margin: 6px 0 6px 20px; padding: 0; }
.msg-text :deep(li) { margin: 3px 0; line-height: 1.7; }
.msg-text :deep(hr) { border: none; border-top: 1px solid #ececec; margin: 14px 0; }
.msg-text :deep(a) { color: #3b82f6; text-decoration: none; border-bottom: 1px dotted rgba(59,130,246,.4); }
.msg-text :deep(a:hover) { color: #1d4ed8; border-bottom-color: #1d4ed8; }
.msg-text :deep(strong) { color: #1e293b; font-weight: 600; }

/* ── Apply card ── */
.apply-card {
  margin-top: 10px;
  padding-top: 10px;
  border-top: 1px solid #f0f0f0;
}
.apply-preview { margin-bottom: 8px; }
.apply-row { display: flex; gap: 8px; font-size: 12px; padding: 2px 0; }
.apply-key { color: #909399; flex-shrink: 0; min-width: 70px; }
.apply-val { color: #303133; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.apply-btn {
  background: #409eff;
  color: #fff;
  border: none;
  border-radius: 6px;
  padding: 5px 14px;
  cursor: pointer;
  font-size: 13px;
  transition: background .15s;
}
.apply-btn:hover { background: #337ecc; }

/* ── Token usage ── */
.msg-token-usage {
  font-size: 11px;
  color: #c0c4cc;
  margin-left: auto;
  white-space: nowrap;
  align-self: center;
}

/* ── Msg actions ── */
.msg-actions {
  display: flex;
  gap: 4px;
  margin-top: 6px;
  opacity: 0;
  transition: opacity .2s;
}
.msg-bubble.assistant:hover .msg-actions { opacity: 1; }
.act-btn {
  background: none;
  border: 1px solid #ececec;
  border-radius: 5px;
  padding: 2px 8px;
  cursor: pointer;
  font-size: 12px;
  color: #606266;
  transition: all .15s;
  display: inline-flex;
  align-items: center;
  gap: 3px;
}
.act-btn:hover { background: #f0f2f5; color: #303133; }
.apply-manual-btn { color: #409eff !important; border-color: #b3d8ff !important; font-weight: 500; }

/* ── Option chips ── */
.option-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 7px;
  margin-top: 8px;
  padding-left: 2px;
}
.option-chip {
  padding: 6px 14px;
  background: #fff;
  border: 1.5px solid #d0e8ff;
  border-radius: 20px;
  cursor: pointer;
  font-size: 13px;
  color: #409eff;
  transition: all .15s;
  text-align: left;
  line-height: 1.4;
}
.option-chip:hover {
  background: #ecf5ff;
  border-color: #409eff;
  transform: translateY(-1px);
  box-shadow: 0 2px 6px rgba(64,158,255,.15);
}

/* ── Images in user msg ── */
.msg-images { display: flex; flex-wrap: wrap; gap: 6px; margin-bottom: 6px; }
.msg-img {
  max-width: 160px;
  max-height: 120px;
  border-radius: 6px;
  cursor: zoom-in;
  object-fit: cover;
}

/* ── Preview overlay ── */
.img-preview-mask {
  position: fixed;
  inset: 0;
  background: rgba(0,0,0,.7);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 9999;
  cursor: zoom-out;
}
.img-preview-full { max-width: 90vw; max-height: 90vh; border-radius: 8px; }

/* ── Streaming ── */
.typing-dots { display: flex; gap: 4px; align-items: center; padding: 2px 0; }
.typing-dots span {
  width: 6px; height: 6px;
  border-radius: 50%;
  background: #c0c4cc;
  animation: bounce 1.2s infinite;
}
.typing-dots span:nth-child(2) { animation-delay: .2s; }
.typing-dots span:nth-child(3) { animation-delay: .4s; }
@keyframes bounce { 0%, 80%, 100% { transform: scale(0.7); } 40% { transform: scale(1.1); } }

@keyframes blink { 50% { opacity: 0; } }
.blink { animation: blink .8s infinite; font-size: 12px; }

/* ── 只读提示条 ── */
.readonly-banner {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  padding: 10px 16px;
  background: #f8fafc;
  border-top: 1px solid #ececec;
  color: #64748b;
  font-size: 12px;
  flex-shrink: 0;
  max-width: 920px;
  width: 100%;
  margin: 0 auto;
  box-sizing: border-box;
}
.readonly-icon {
  display: inline-flex;
  align-items: center;
  color: #94a3b8;
}

/* ── Input area (极简风: 无硬边框, 居中容器) ── */
.chat-input-area {
  flex-shrink: 0;
  background: transparent;
  padding: 10px 24px 16px;
  max-width: 920px;
  width: 100%;
  margin: 0 auto;
  box-sizing: border-box;
}
@container (max-width: 600px) {
  .chat-input-area { padding: 8px 14px 12px; }
}

.attachments-bar {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-bottom: 8px;
}
/* ── Drag overlay ── */
.drag-overlay {
  position: absolute;
  inset: 0;
  z-index: 100;
  background: rgba(15, 23, 42, 0.65);  /* 深色半透明，醒目 */
  border: 2px dashed #60a5fa;
  border-radius: 12px;
  display: flex;
  align-items: center;
  justify-content: center;
  backdrop-filter: blur(4px);
  pointer-events: none;  /* 不拦截事件，由父层统一处理 drop */
}
.drag-overlay-content {
  text-align: center;
  pointer-events: none;
}
.drag-overlay-icon   { font-size: 48px; margin-bottom: 12px; }
.drag-overlay-title  { font-size: 18px; font-weight: 700; color: #fff; margin-bottom: 6px; text-shadow: 0 1px 4px rgba(0,0,0,.4); }
.drag-overlay-hint   { font-size: 13px; color: rgba(255,255,255,.7); }
.drag-fade-enter-active, .drag-fade-leave-active { transition: opacity .15s; }
.drag-fade-enter-from, .drag-fade-leave-to { opacity: 0; }

.ai-chat { position: relative; }

/* ── Attachments ── */
.attach-thumb { position: relative; display: inline-block; }
.attach-thumb img { width: 48px; height: 48px; object-fit: cover; border-radius: 6px; border: 1px solid #ececec; }
.remove-attach {
  position: absolute;
  top: -5px; right: -5px;
  width: 16px; height: 16px;
  background: #f56c6c;
  color: #fff;
  border: none;
  border-radius: 50%;
  cursor: pointer;
  font-size: 11px;
  line-height: 1;
  display: flex; align-items: center; justify-content: center;
  padding: 0;
}

.attach-file-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  background: #f1f5f9;
  border: 1px solid #e2e8f0;
  border-radius: 20px;
  padding: 4px 10px 4px 8px;
  font-size: 12px;
}
.attach-file-uploading { border-color: #93c5fd; background: #eff6ff; }
.attach-file-error     { border-color: #fca5a5; background: #fef2f2; }
.attach-file-icon  { font-size: 14px; }
.attach-file-name  { color: #334155; font-weight: 500; max-width: 120px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.attach-file-size  { color: #94a3b8; font-size: 11px; }
.attach-file-remove {
  background: none;
  border: none;
  color: #94a3b8;
  cursor: pointer;
  font-size: 14px;
  padding: 0;
  line-height: 1;
  margin-left: 2px;
}
.attach-file-remove:hover { color: #f56c6c; }

/* Cursor 风输入区: 克制灰调, 无蓝色 focus 环, 依靠边框深浅暗示状态 */
.input-row {
  display: flex;
  gap: 6px;
  align-items: flex-end;
  background: #f6f6f7;
  border: 1px solid #e6e6e8;
  border-radius: 10px;
  padding: 8px 8px 8px 12px;
  transition: border-color .12s, background .12s;
}
.input-row:hover { border-color: #d4d4d8; }
.input-row:focus-within {
  border-color: #9ca3af;
  background: #fff;
}
.textarea-wrap { flex: 1; min-width: 0; }
.chat-textarea {
  width: 100%;
  resize: none;
  border: none;
  padding: 4px 0;
  font-size: 14px;
  font-family: inherit;
  color: #1e293b;
  background: transparent;
  outline: none;
  box-sizing: border-box;
  line-height: 1.6;
  overflow-y: hidden;
  max-height: 200px;
}
.chat-textarea:disabled { opacity: .55; cursor: not-allowed; }
.chat-textarea::placeholder { color: #a1a1aa; font-weight: 400; }

/* Cursor 风操作区: 克制灰调, 无蓝色主色 */
.input-actions {
  display: flex;
  flex-direction: row;
  align-items: flex-end;
  gap: 4px;
}
.icon-btn {
  width: 28px; height: 28px;
  display: flex; align-items: center; justify-content: center;
  border-radius: 6px;
  cursor: pointer;
  font-size: 14px;
  color: #71717a;
  background: transparent;
  border: none;
  transition: background .12s, color .12s;
}
.icon-btn:hover { background: rgba(0,0,0,0.04); color: #3f3f46; }
.send-btn {
  width: 28px; height: 28px;
  background: transparent;
  color: #a1a1aa;
  border: 1px solid transparent;
  border-radius: 6px;
  cursor: pointer;
  font-size: 13px;
  display: flex; align-items: center; justify-content: center;
  transition: background .12s, color .12s, border-color .12s;
  flex-shrink: 0;
}
.send-btn:hover:not(:disabled) { background: rgba(0,0,0,0.04); color: #3f3f46; }
/* 有内容 / 非 disabled → 变深色实心按钮（即 Cursor 里"可发送"的那种强调态） */
.send-btn:not(:disabled) {
  background: #18181b;
  color: #fff;
  border-color: #18181b;
}
.send-btn:not(:disabled):hover { background: #27272a; border-color: #27272a; }
.send-btn:disabled { background: transparent; color: #d4d4d8; border-color: transparent; cursor: not-allowed; }
.send-btn:disabled { background: #c0c4cc; cursor: not-allowed; }

.input-hint { font-size: 11px; color: #cbd5e1; margin-top: 6px; text-align: center; }

/* 档位 chip 轻量排 —— 仅在输入为空时显示，不干扰正常打字 */
.mode-chips {
  display: flex; gap: 6px; flex-wrap: wrap;
  margin: 0 2px 8px;
}
.mode-chip {
  padding: 2px 9px;
  font-size: 11px;
  color: #64748b;
  background: transparent;
  border: 1px solid #e5e7eb;
  border-radius: 10px;
  cursor: pointer;
  user-select: none;
  transition: all 0.15s;
  line-height: 18px;
}
.mode-chip:hover {
  color: #18181b;
  border-color: #d4d4d8;
  background: #fafafa;
}

/* ── Spinner ── */
@keyframes spin { to { transform: rotate(360deg); } }
.spinner {
  width: 14px; height: 14px;
  border: 2px solid rgba(255,255,255,.4);
  border-top-color: #fff;
  border-radius: 50%;
  animation: spin .6s linear infinite;
  display: inline-block;
}

/* ── History loading ── */
.history-loading {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 10px;
  padding: 40px 0;
  color: #909399;
}
.history-loading-dots {
  display: flex;
  gap: 5px;
}
.history-loading-dots span {
  width: 8px; height: 8px;
  border-radius: 50%;
  background: #c0c4cc;
  animation: bounce 1.2s infinite;
}
.history-loading-dots span:nth-child(2) { animation-delay: .2s; }
.history-loading-dots span:nth-child(3) { animation-delay: .4s; }
.history-loading-text { font-size: 13px; }

/* ── Compact mode ── */
.compact .chat-messages { padding: 10px; gap: 10px; }
.compact .msg-bubble { padding: 8px 11px; font-size: 13px; }
.compact .chat-input-area { padding: 8px; }
.compact .chat-textarea { font-size: 13px; padding: 7px 10px; }
.compact .input-hint { display: none; }

/* ── Mobile ── */
@media (max-width: 768px) {
  .chat-input-area { padding: 8px 10px 10px; }
  .chat-textarea { font-size: 15px; min-height: 44px; padding: 10px 12px; }
  .send-btn { min-width: 40px; height: 40px; font-size: 16px; border-radius: 8px; }
  .input-hint { display: none; }
  .msg-bubble { font-size: 15px; line-height: 1.6; }
  .msg-bubble.user { border-radius: 18px 18px 4px 18px; }
  .msg-bubble.assistant { border-radius: 4px 18px 18px 18px; }
  .msg-col { max-width: 88%; }
  .chat-messages { padding: 12px 10px; gap: 10px; }
  .tool-step-summary { display: none; } /* hide summary text on mobile to save space */
}

/* ── Mainstream 2026 Harness UX Styles ──────────────────────────────────── */
.stopped-footer {
  margin-top: 8px;
  padding-top: 6px;
  border-top: 1px dashed #e2e8f0;
  font-size: 11.5px;
  color: #64748b;
}

.msg-cache-badge {
  display: inline-block;
  margin-left: 6px;
  padding: 1px 6px;
  border-radius: 999px;
  background: #ecfdf5;
  color: #059669;
  font-weight: 500;
}

.msg-trace-link {
  margin-left: 6px;
  font-size: 11px;
  color: #64748b;
  text-decoration: none;
  padding: 1px 6px;
  border-radius: 4px;
  transition: background .12s, color .12s;
}
.msg-trace-link:hover {
  background: #f1f5f9;
  color: #18181b;
}

/* Code block header with one-click copy */
:deep(.code-header) {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 4px 10px;
  background: #1e293b;
  border-bottom: 1px solid rgba(255, 255, 255, 0.08);
  border-radius: 8px 8px 0 0;
}
:deep(.code-header .code-lang) {
  position: static;
  padding: 0;
  background: transparent;
  font-size: 11px;
  color: #94a3b8;
  text-transform: lowercase;
}
:deep(.code-copy-btn) {
  background: rgba(255, 255, 255, 0.08);
  color: #cbd5e1;
  border: none;
  border-radius: 4px;
  padding: 2px 8px;
  font-size: 11px;
  cursor: pointer;
  transition: background .12s, color .12s;
}
:deep(.code-copy-btn:hover) {
  background: rgba(255, 255, 255, 0.18);
  color: #fff;
}
:deep(.code-copy-btn.copied) {
  background: #059669;
  color: #fff;
}

/* Unified diff viewer inside edit tool cards */
.tool-diff {
  background: #0f172a;
  border-radius: 6px;
  padding: 8px 0;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
  line-height: 1.5;
  overflow-x: auto;
  max-height: 260px;
  overflow-y: auto;
}
.diff-line {
  padding: 1px 10px;
  white-space: pre;
}
.diff-del {
  background: rgba(239, 68, 68, 0.18);
  color: #fca5a5;
}
.diff-add {
  background: rgba(34, 197, 94, 0.18);
  color: #86efac;
}

/* Inline tool approval card inside chat stream */
.inline-approval-stack {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-top: 6px;
}
.inline-approval-card {
  background: #fffbeb;
  border: 1px solid #f59e0b;
  border-radius: 10px;
  padding: 12px 14px;
  box-shadow: 0 2px 8px rgba(245, 158, 11, 0.12);
}
.ia-head {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  margin-bottom: 8px;
}
.ia-badge {
  background: #fef3c7;
  color: #b45309;
  font-size: 11px;
  font-weight: 600;
  padding: 2px 8px;
  border-radius: 999px;
}
.ia-title {
  font-size: 13px;
  color: #1e293b;
}
.ia-tool {
  font-size: 11.5px;
  background: rgba(15, 23, 42, 0.06);
  padding: 1px 6px;
  border-radius: 4px;
  color: #334155;
}
.ia-spacer { flex: 1; }
.ia-countdown {
  font-size: 11px;
  color: #b45309;
  font-variant-numeric: tabular-nums;
}
.ia-input {
  margin: 0 0 10px;
  padding: 8px 10px;
  background: #fff;
  border: 1px solid #fde68a;
  border-radius: 6px;
  font-size: 12px;
  line-height: 1.45;
  color: #334155;
  max-height: 140px;
  overflow: auto;
  white-space: pre-wrap;
  word-break: break-all;
}
.ia-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}
.ia-reason {
  flex: 1;
  min-width: 0;
  padding: 6px 10px;
  font-size: 12px;
  border: 1px solid #e2e8f0;
  border-radius: 6px;
  background: #fff;
  outline: none;
}
.ia-reason:focus { border-color: #f59e0b; }
.ia-btn {
  padding: 6px 12px;
  font-size: 12px;
  font-weight: 600;
  border-radius: 6px;
  border: none;
  cursor: pointer;
  white-space: nowrap;
  transition: opacity .12s;
}
.ia-btn:disabled { opacity: 0.5; cursor: not-allowed; }
.ia-btn.approve { background: #16a34a; color: #fff; }
.ia-btn.approve:hover:not(:disabled) { background: #15803d; }
.ia-btn.deny { background: #fff; color: #dc2626; border: 1px solid #fca5a5; }
.ia-btn.deny:hover:not(:disabled) { background: #fef2f2; }

/* Floating slash command palette */
.chat-input-area { position: relative; }
.slash-menu {
  position: absolute;
  left: 24px;
  right: 24px;
  bottom: calc(100% - 4px);
  background: #fff;
  border: 1px solid #e2e8f0;
  border-radius: 10px;
  box-shadow: 0 10px 28px rgba(15, 23, 42, 0.14);
  padding: 6px;
  z-index: 40;
  max-height: 280px;
  overflow-y: auto;
}
.slash-menu-head {
  font-size: 11px;
  color: #94a3b8;
  padding: 4px 10px 6px;
  border-bottom: 1px solid #f1f5f9;
  margin-bottom: 4px;
}
.slash-item {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 7px 10px;
  border: none;
  background: transparent;
  border-radius: 6px;
  cursor: pointer;
  text-align: left;
  font-size: 13px;
  color: #1e293b;
}
.slash-item.active,
.slash-item:hover {
  background: #f1f5f9;
}
.slash-icon { width: 18px; text-align: center; flex-shrink: 0; }
.slash-cmd {
  font-size: 12.5px;
  font-weight: 600;
  color: #0f172a;
  min-width: 78px;
}
.slash-desc {
  font-size: 12px;
  color: #64748b;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* Harness live status bar above input */
.harness-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  margin: 0 2px 6px;
  font-size: 11.5px;
  color: #64748b;
}
.hb-item {
  padding: 1px 7px;
  border-radius: 999px;
  background: #f1f5f9;
  font-variant-numeric: tabular-nums;
}
.hb-item.ctx-warn { background: #fef3c7; color: #b45309; }
.hb-item.ctx-danger { background: #fee2e2; color: #dc2626; font-weight: 600; }
.hb-btn {
  padding: 1px 8px;
  border-radius: 999px;
  border: 1px solid #e2e8f0;
  background: #fff;
  color: #475569;
  font-size: 11px;
  cursor: pointer;
  transition: all .12s;
}
.hb-btn:hover:not(:disabled) { border-color: #94a3b8; color: #0f172a; }
.hb-btn:disabled { opacity: 0.5; cursor: not-allowed; }
.hb-cache {
  padding: 1px 7px;
  border-radius: 999px;
  background: #ecfdf5;
  color: #059669;
  font-weight: 500;
}
.hb-spacer { flex: 1; }
.hb-stop-hint { color: #ef4444; font-weight: 500; }
.hb-slash-hint { color: #94a3b8; }
.hb-slash-hint code {
  background: #f1f5f9;
  padding: 0 4px;
  border-radius: 3px;
  color: #475569;
}

/* Real-time stop button */
.stop-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 28px;
  padding: 0 10px;
  background: #dc2626;
  color: #fff;
  border: none;
  border-radius: 6px;
  cursor: pointer;
  font-size: 12px;
  font-weight: 600;
  flex-shrink: 0;
  transition: background .12s;
}
.stop-btn:hover:not(:disabled) { background: #b91c1c; }
.stop-btn:disabled { opacity: 0.6; cursor: not-allowed; }
.stop-square {
  width: 8px;
  height: 8px;
  border-radius: 1.5px;
  background: #fff;
  display: inline-block;
}
</style>
