<template>
  <el-container class="agent-detail">
    <el-header class="detail-header">
      <div class="header-left">
        <el-button :icon="ArrowLeft" @click="$router.push('/agents')" circle size="small" />
        <div class="detail-title-block">
          <h2 class="detail-title">{{ agent?.name || '...' }}</h2>
          <el-text type="info" class="detail-model-mobile">{{ agent?.model }}</el-text>
        </div>
        <el-tag :type="statusType(agent?.status)" size="small">{{ statusLabel(agent?.status) }}</el-tag>
      </div>
      <el-text type="info" class="detail-model-desktop">{{ agent?.model }}</el-text>
    </el-header>

    <el-main>
      <el-tabs v-model="activeTab" class="agent-tabs">
        <!-- Tab 1: Chat with session sidebar -->
        <el-tab-pane label="对话" name="chat">
          <div class="chat-layout">
            <!-- Mobile: session sidebar toggle -->
            <button class="mobile-session-toggle" @click="mobileSessionOpen = !mobileSessionOpen">
              <svg width="14" height="14" viewBox="0 0 24 24" fill="currentColor" style="flex-shrink:0"><path d="M3 18h18v-2H3v2zm0-5h18v-2H3v2zm0-7v2h18V6H3z"/></svg>
              历史对话
              <span class="session-count-badge">{{ agentSessions.length }}</span>
              <svg width="12" height="12" viewBox="0 0 24 24" fill="currentColor" style="margin-left:auto" :style="{transform: mobileSessionOpen ? 'rotate(180deg)' : ''}"><path d="M7 10l5 5 5-5z"/></svg>
            </button>

            <!-- Session History Sidebar -->
            <div class="session-sidebar" :class="{ 'mobile-session-open': mobileSessionOpen }">
              <div class="session-sidebar-header">
                <span class="sidebar-title">所有对话</span>
                <el-button size="small" type="primary" plain @click="newSession" :icon="Plus">新建</el-button>
              </div>

              <div class="session-list" v-loading="sessionsLoading">
                <div
                  v-for="item in allSidebarItems"
                  :key="item.type + ':' + item.id"
                  :class="['session-item', { active: isSelectedItem(item) }]"
                  :style="{ '--src-color': sourceColor(item.source) }"
                  :title="sourceTag(item.source).label + ' · ' + item.label"
                  @click="selectSidebarItem(item)"
                >
                  <div class="session-item-title">{{ item.label }}</div>
                  <div class="session-item-meta">
                    <span class="session-src-dot" :style="{ background: sourceColor(item.source) }" />
                    <span class="session-item-src-text">{{ sourceTag(item.source).label }}</span>
                    <span class="session-meta-dot">·</span>
                    <span>{{ item.messageCount }}</span>
                    <span class="session-meta-dot">·</span>
                    <span class="session-item-time">{{ formatRelative(item.lastAt) }}</span>
                  </div>
                </div>

                <div v-if="!sessionsLoading && !allSidebarItems.length" class="session-empty">
                  还没有对话记录
                </div>
              </div>

              <!-- @ 其他成员面板 -->
              <div class="at-panel">
                <el-button
                  size="small"
                  plain
                  class="at-toggle-btn"
                  @click="toggleAtPanel"
                >
                  <span class="at-icon">@</span> 其他成员
                </el-button>

                <!-- 内联转发表单 -->
                <div v-if="showAtPanel" class="at-form">
                  <el-select
                    v-model="atTargetId"
                    placeholder="选择成员"
                    size="small"
                    style="width: 100%; margin-bottom: 6px"
                    @change="onAtAgentSelect"
                  >
                    <el-option
                      v-for="a in otherAgents"
                      :key="a.id"
                      :label="a.name"
                      :value="a.id"
                    />
                  </el-select>

                  <el-input
                    v-model="atMessage"
                    type="textarea"
                    :rows="3"
                    placeholder="输入要转发的消息…"
                    size="small"
                    style="margin-bottom: 6px"
                  />

                  <el-button
                    type="primary"
                    size="small"
                    style="width: 100%"
                    :loading="atSending"
                    :disabled="!atTargetId || !atMessage.trim()"
                    @click="sendAtMessage"
                  >
                    转发
                  </el-button>
                </div>
              </div>
            </div>
          

            <!-- Chat Area -->
            <div class="chat-area">
              <!-- 所有对话统一用 AiChat 渲染 —— 面板会话可输入，渠道会话只读 -->
              <AiChat
                ref="aiChatRef"
                :agent-id="agentId"
                :scenario="'agent-detail'"
                :welcome-message="`你好！我是 **${agent?.name || 'AI'}**，有什么可以帮你的？`"
                height="calc(100vh - 145px)"
                :show-thinking="true"
                :no-model="modelsLoaded && modelList.length === 0"
                :read-only="isReadOnlySession"
                :read-only-reason="readOnlyReason"
                :model-unavailable="currentModelUnavailable?.reason"
                @session-change="onSessionChange"
              />
              <!-- 加载历史时的浮层（避免 AiChat 在底下闪烁）-->
              <div v-if="historyLoading" class="history-loading-overlay">
                <el-icon class="is-loading" :size="22" color="#94a3b8"><Loading /></el-icon>
                <span>加载对话中…</span>
              </div>
            </div>
          </div>
        </el-tab-pane>

        <!-- Tab 2: 工作区（紧跟对话）-->
        <el-tab-pane label="工作区" name="workspace">
          <WorkspaceChatLayout
            :agent-id="agentId"
            style="height: calc(100vh - 145px);"
          />
        </el-tab-pane>

        <!-- Tab 3: Identity & Soul -->
        <el-tab-pane label="身份 & 灵魂" name="identity">
          <!-- 基本设置卡片 -->
          <el-card style="margin-bottom: 16px;">
            <template #header>
              <span style="font-weight: 600;">基本设置</span>
            </template>
            <el-form label-width="80px" size="default">
              <el-form-item label="使用模型">
                <div style="display:flex; flex-direction:column; gap:8px">
                  <div style="display:flex; align-items:center; gap:10px">
                    <el-select
                      v-model="agentModelId"
                      placeholder="选择模型"
                      style="width: 300px"
                    >
                      <el-option
                        v-for="m in modelList"
                        :key="m.id"
                        :label="m.name || m.model"
                        :value="m.id"
                      >
                        <div style="display:flex; justify-content:space-between; align-items:center; width:100%">
                          <span :style="m.supportsTools === false ? 'color:#999' : ''">
                            {{ m.name || m.model }}
                          </span>
                          <div style="display:flex; align-items:center; gap:6px">
                            <el-tag
                              v-if="m.supportsTools === false"
                              size="small"
                              type="warning"
                              style="font-size:10px; padding:0 4px; height:16px; line-height:16px"
                            >无工具</el-tag>
                            <span style="color:#bbb; font-size:12px">{{ m.provider }}</span>
                          </div>
                        </div>
                      </el-option>
                    </el-select>
                    <el-button
                      type="primary"
                      :loading="agentModelSaving"
                      @click="saveAgentModel"
                      :disabled="!agentModelId"
                    >保存</el-button>
                  </div>
                  <!-- 备用容灾模型（企业高可用自动故障转移） -->
                  <div style="display:flex; align-items:center; gap:10px; margin-top:4px">
                    <el-select
                      v-model="agentFallbackModelId"
                      placeholder="备用容灾模型（可选：主模型限流或超时自动无缝切换）"
                      clearable
                      style="width: 300px"
                    >
                      <el-option
                        v-for="m in modelList.filter(x => x.id !== agentModelId)"
                        :key="m.id"
                        :label="`🔁 ${m.name || m.model}（${m.provider}）`"
                        :value="m.id"
                      />
                    </el-select>
                    <span style="font-size:12px;color:#94a3b8">主模型异常时自动接管</span>
                  </div>
                  <!-- 选中了不支持工具的模型时显示警告 -->
                  <el-alert
                    v-if="selectedModelNoTools"
                    type="warning"
                    :closable="false"
                    show-icon
                    style="padding:6px 12px"
                  >
                    <template #title>
                      <span style="font-size:13px">
                        当前模型 <b>不支持工具调用</b>，文件读写、代码执行等功能将无法使用。如需完整能力，请切换到支持工具的模型。
                      </span>
                    </template>
                  </el-alert>
                </div>
              </el-form-item>
            </el-form>
          </el-card>

          <el-row :gutter="20">
            <el-col :xs="24" :sm="12">
              <el-card header="IDENTITY.md" style="margin-bottom: 16px;">
                <el-input
                  v-model="identityContent"
                  type="textarea"
                  :rows="15"
                  @blur="saveFile('IDENTITY.md', identityContent)"
                />
              </el-card>
            </el-col>
            <el-col :xs="24" :sm="12">
              <el-card header="SOUL.md">
                <el-input
                  v-model="soulContent"
                  type="textarea"
                  :rows="15"
                  @blur="saveFile('SOUL.md', soulContent)"
                />
              </el-card>
            </el-col>
          </el-row>

          <!-- ══ 用户档案（给 AI 看的"你正在服务谁"）═══════════════════════════ -->
          <el-card style="margin-top: 16px;">
            <template #header>
              <div style="display:flex;align-items:center;justify-content:space-between;">
                <span style="font-weight:600;font-size:14px;">
                  👤 用户档案
                  <span style="margin-left:6px;font-size:12px;color:#64748b;font-weight:400;">
                    写一份简短的自我介绍给 AI · 每次对话开始时会自动读取
                  </span>
                </span>
                <el-text size="small" type="info">memory/core/user-profile.md</el-text>
              </div>
            </template>
            <el-input
              v-model="userProfileContent"
              type="textarea"
              :rows="14"
              :placeholder="userProfilePlaceholder"
              @blur="saveUserProfile"
            />
            <div style="margin-top: 8px; font-size: 12px; color: #94a3b8;">
              💡 写你愿意让 AI 知道的任何信息：称呼、时区、工作、兴趣、沟通偏好、禁忌。空着也 OK，AI 不会假装认识你。
            </div>
          </el-card>

          <!-- ══ 能力愿望清单（AI 自主表达）════════════════════════════════════ -->
          <el-card v-if="wishlist && wishlist.total > 0" style="margin-top: 16px;">
            <template #header>
              <div style="display:flex;align-items:center;justify-content:space-between;">
                <span style="font-weight:600;font-size:14px;">
                  💭 能力愿望清单
                  <span style="margin-left:6px;font-size:12px;color:#64748b;font-weight:400;">
                    这是我主动记录的能力缺口 · 共 {{ wishlist.total }} 条
                  </span>
                </span>
                <el-button size="small" :loading="wishlistLoading" @click="loadWishlist">
                  <el-icon><Refresh /></el-icon> 刷新
                </el-button>
              </div>
            </template>
            <div>
              <div v-for="(w, idx) in wishlist.wishes" :key="idx" class="wish-item">
                <div class="wish-head">
                  <span class="wish-title">{{ w.title }}</span>
                  <el-tag v-if="w.priority" size="small" :type="wishPriorityType(w.priority)" effect="plain" class="wish-pri">
                    {{ w.priority }}
                  </el-tag>
                  <span class="wish-time">{{ w.createdAt }}</span>
                </div>
                <div v-if="w.reason" class="wish-reason">{{ w.reason }}</div>
              </div>
            </div>
          </el-card>
        </el-tab-pane>

        <!-- Tab 3: Relations -->
        <el-tab-pane label="关系" name="relations">
          <el-row :gutter="20">
            <!-- Left: form + table -->
            <el-col :span="14">
              <!-- Add relation form -->
              <el-card style="margin-bottom: 16px;">
                <template #header>
                  <span style="font-weight: 600;">添加关系</span>
                </template>
                <el-form :model="newRelation" label-position="top" size="default">
                  <el-row :gutter="12">
                    <el-col :span="10">
                      <el-form-item label="关联成员">
                        <el-select
                          v-model="newRelation.agentId"
                          placeholder="选择系统成员"
                          filterable
                          style="width: 100%;"
                          @change="onRelationAgentChange"
                        >
                          <el-option
                            v-for="a in otherAgents"
                            :key="a.id"
                            :label="a.name"
                            :value="a.id"
                          >
                            <div style="display: flex; align-items: center; gap: 8px;">
                              <div style="width: 24px; height: 24px; border-radius: 50%; display: flex; align-items: center; justify-content: center; font-size: 11px; color: #fff; flex-shrink: 0;"
                                :style="{ background: avatarColor(a.id) }">
                                {{ a.name.charAt(0) }}
                              </div>
                              <span>{{ a.name }}</span>
                            </div>
                          </el-option>
                        </el-select>
                      </el-form-item>
                    </el-col>
                    <el-col :span="7">
                      <el-form-item label="关系类型">
                        <el-select v-model="newRelation.relationType" style="width: 100%;">
                          <el-option label="上级" value="上级" />
                          <el-option label="下级" value="下级" />
                          <el-option label="平级协作" value="平级协作" />
                          <el-option label="支持" value="支持" />
                        </el-select>
                      </el-form-item>
                    </el-col>
                    <el-col :span="7">
                      <el-form-item label="协作程度">
                        <el-select v-model="newRelation.strength" style="width: 100%;">
                          <el-option label="核心" value="核心" />
                          <el-option label="常用" value="常用" />
                          <el-option label="偶尔" value="偶尔" />
                        </el-select>
                      </el-form-item>
                    </el-col>
                  </el-row>
                  <el-row :gutter="12">
                    <el-col :span="18">
                      <el-form-item label="说明（选填）">
                        <el-input v-model="newRelation.desc" placeholder="简要描述这段关系..." />
                      </el-form-item>
                    </el-col>
                    <el-col :span="6">
                      <el-form-item label=" ">
                        <el-button
                          type="primary"
                          style="width: 100%;"
                          :disabled="!newRelation.agentId || !newRelation.relationType || !newRelation.strength"
                          :loading="relationsSaving"
                          @click="addRelation"
                        >
                          添加
                        </el-button>
                      </el-form-item>
                    </el-col>
                  </el-row>
                </el-form>
              </el-card>

              <!-- Relations table -->
              <el-card>
                <template #header>
                  <span style="font-weight: 600;">已有关系 <el-badge :value="parsedRelations.length" type="info" style="margin-left: 4px;" /></span>
                </template>
                <div v-if="parsedRelations.length === 0" style="text-align: center; color: #c0c4cc; padding: 32px 0; font-size: 14px;">
                  暂无关系，请在上方添加
                </div>
                <el-table v-else :data="parsedRelations" size="small" style="width: 100%;">
                  <el-table-column label="成员" min-width="120">
                    <template #default="{ row }">
                      <div style="display: flex; align-items: center; gap: 8px;">
                        <div style="width: 28px; height: 28px; border-radius: 50%; display: flex; align-items: center; justify-content: center; font-size: 12px; color: #fff; flex-shrink: 0;"
                          :style="{ background: avatarColor(row.agentId) }">
                          {{ row.agentName.charAt(0) }}
                        </div>
                        <span style="font-size: 13px;">{{ row.agentName }}</span>
                      </div>
                    </template>
                  </el-table-column>
                  <el-table-column label="类型" width="100">
                    <template #default="{ row }">
                      <el-tag :type="relationTypeColor(row.relationType)" size="small">{{ row.relationType }}</el-tag>
                    </template>
                  </el-table-column>
                  <el-table-column label="程度" width="80">
                    <template #default="{ row }">
                      <el-tag :type="strengthColor(row.strength)" size="small" effect="plain">{{ row.strength }}</el-tag>
                    </template>
                  </el-table-column>
                  <el-table-column label="说明" min-width="120" show-overflow-tooltip>
                    <template #default="{ row }">
                      <span style="font-size: 13px; color: #606266;">{{ row.desc || '—' }}</span>
                    </template>
                  </el-table-column>
                  <el-table-column label="操作" width="70" fixed="right">
                    <template #default="{ $index }">
                      <el-button
                        type="danger"
                        link
                        size="small"
                        @click="deleteRelation($index)"
                      >删除</el-button>
                    </template>
                  </el-table-column>
                </el-table>
              </el-card>
            </el-col>

            <!-- Right: preview cards -->
            <el-col :span="10">
              <el-card header="关系预览">
                <div v-if="parsedRelations.length === 0" style="text-align: center; color: #c0c4cc; padding: 40px 0;">
                  暂无关系数据
                </div>
                <div v-else class="relations-list">
                  <div v-for="row in parsedRelations" :key="row.agentId" class="relation-card">
                    <div class="relation-avatar" :style="{ background: avatarColor(row.agentId) }">
                      {{ row.agentName.charAt(0).toUpperCase() }}
                    </div>
                    <div class="relation-info">
                      <div class="relation-name">{{ row.agentName }}</div>
                      <div class="relation-tags">
                        <el-tag :type="relationTypeColor(row.relationType)" size="small">{{ row.relationType }}</el-tag>
                        <el-tag :type="strengthColor(row.strength)" size="small" effect="plain">{{ row.strength }}</el-tag>
                      </div>
                      <div class="relation-desc">{{ row.desc }}</div>
                    </div>
                  </div>
                </div>
              </el-card>
            </el-col>
          </el-row>
        </el-tab-pane>

        <!-- Tab 4: Memory Tree -->
        <el-tab-pane label="记忆" name="memory">
          <!-- Memory Config Card -->
          <el-card style="margin-bottom: 16px;" shadow="never">
            <template #header>
              <div style="display: flex; align-items: center; justify-content: space-between;">
                <span style="font-weight: 600;">自动记忆</span>
                <el-switch
                  v-model="memCfg.enabled"
                  active-text="已开启"
                  inactive-text="已关闭"
                  @change="saveMemConfig"
                />
              </div>
            </template>
            <el-form :model="memCfg" label-position="top" size="small" :disabled="!memCfg.enabled">
              <el-row :gutter="16">
                <el-col :span="6">
                  <el-form-item label="整理频率">
                    <el-select v-model="memCfg.schedule" style="width: 100%;">
                      <el-option label="每小时" value="hourly" />
                      <el-option label="每6小时" value="every6h" />
                      <el-option label="每天" value="daily" />
                      <el-option label="每周" value="weekly" />
                    </el-select>
                  </el-form-item>
                </el-col>
                <el-col :span="5">
                  <el-form-item label="每个会话保留轮数">
                    <el-input-number
                      v-model="memCfg.keepTurns"
                      :min="1"
                      :max="20"
                      style="width: 100%;"
                    />
                  </el-form-item>
                </el-col>
                <el-col :span="13">
                  <el-form-item label="记录重点（留空则自动）">
                    <el-input
                      v-model="memCfg.focusHint"
                      placeholder="例如：记录数学解题步骤和用户常见错误"
                    />
                  </el-form-item>
                </el-col>
              </el-row>
              <div style="display: flex; gap: 8px; margin-top: 4px;">
                <el-button type="primary" size="small" :loading="memCfgSaving" @click="saveMemConfig">
                  保存设置
                </el-button>
                <el-button size="small" :loading="memConsolidating" @click="consolidateNow">
                  立即整理
                </el-button>
                <el-text type="info" size="small" style="align-self: center; margin-left: 4px;">
                  整理后：LLM提炼摘要写入 MEMORY.md，每个会话只保留最近 {{ memCfg.keepTurns }} 轮对话
                </el-text>
              </div>
            </el-form>
          </el-card>

          <!-- Consolidation Log Card -->
          <el-card style="margin-bottom: 16px;" shadow="never">
            <template #header>
              <div style="display: flex; align-items: center; justify-content: space-between;">
                <span style="font-weight: 600;">整理日志</span>
                <el-button size="small" text @click="loadMemLogs" :loading="memLogsLoading">刷新</el-button>
              </div>
            </template>
            <div v-if="memLogs.length === 0 && !memLogsLoading" style="text-align: center; color: #c0c4cc; padding: 16px 0; font-size: 13px;">
              暂无运行记录，点击「立即整理」触发第一次
            </div>
            <el-table v-else :data="memLogs.slice(0, 20)" size="small">
              <el-table-column label="时间" width="160">
                <template #default="{ row }">
                  <span style="font-size: 12px;">{{ formatTimestamp(row.timestamp) }}</span>
                </template>
              </el-table-column>
              <el-table-column label="状态" width="72">
                <template #default="{ row }">
                  <el-tag :type="row.status === 'ok' ? 'success' : 'danger'" size="small">{{ row.status }}</el-tag>
                </template>
              </el-table-column>
              <el-table-column label="结果" min-width="200" show-overflow-tooltip>
                <template #default="{ row }">
                  <span style="font-size: 12px; color: #606266;">{{ row.message || '—' }}</span>
                </template>
              </el-table-column>
            </el-table>
          </el-card>

          <div class="memory-toolbar" style="margin-bottom: 12px; display: flex; gap: 8px;">
            <el-button type="primary" size="small" @click="showNewMemoryFile = true">
              <el-icon><Plus /></el-icon> 新建文件
            </el-button>
            <el-button size="small" @click="showDailyEntry = true">
              <el-icon><EditPen /></el-icon> 添加日志
            </el-button>
            <el-button size="small" @click="loadMemoryTree">
              <el-icon><Refresh /></el-icon> 刷新
            </el-button>
          </div>
          <el-row :gutter="16">
            <!-- Left: tree navigator (30%) -->
            <el-col :span="7">
              <el-card header="记忆目录" shadow="hover">
                <el-tree
                  :data="memoryTreeData"
                  :props="{ label: 'name', children: 'children', isLeaf: (d: any) => !d.isDir }"
                  @node-click="handleMemoryNodeClick"
                  highlight-current
                  default-expand-all
                  :expand-on-click-node="false"
                >
                  <template #default="{ data }">
                    <span style="display: flex; align-items: center; gap: 4px; font-size: 13px;">
                      <el-icon v-if="data.isDir" style="color: #E6A23C"><FolderOpened /></el-icon>
                      <el-icon v-else style="color: #409EFF"><Document /></el-icon>
                      <span>{{ data.name }}</span>
                      <el-text v-if="!data.isDir && data.size" type="info" size="small" style="margin-left: auto">
                        {{ formatSize(data.size) }}
                      </el-text>
                    </span>
                  </template>
                </el-tree>
                <el-empty v-if="memoryTreeData.length === 0" description="记忆树为空" :image-size="40" />
              </el-card>
            </el-col>
            <!-- Right: file editor (70%) -->
            <el-col :span="17">
              <el-card shadow="hover">
                <template #header>
                  <div style="display: flex; align-items: center; justify-content: space-between;">
                    <el-breadcrumb separator="/">
                      <el-breadcrumb-item>memory</el-breadcrumb-item>
                      <el-breadcrumb-item v-for="(seg, i) in memoryFileBreadcrumb" :key="i">{{ seg }}</el-breadcrumb-item>
                    </el-breadcrumb>
                    <el-button v-if="memoryEditPath" type="primary" size="small" @click="saveMemoryFile" :loading="memorySaving">保存</el-button>
                  </div>
                </template>
                <template v-if="memoryEditPath">
                  <el-input
                    v-model="memoryEditContent"
                    type="textarea"
                    :rows="22"
                    style="font-family: monospace;"
                  />
                </template>
                <template v-else>
                  <el-empty description="点击左侧文件查看和编辑" :image-size="60" />
                </template>
              </el-card>
            </el-col>
          </el-row>

          <!-- New memory file dialog -->
          <el-dialog v-model="showNewMemoryFile" title="新建记忆文件" width="480px">
            <el-form label-width="80px">
              <el-form-item label="路径">
                <el-input v-model="newMemoryPath" placeholder="例如: projects/my-project.md 或 topics/cooking.md" />
                <el-text type="info" size="small" style="margin-top: 4px">相对于 memory/ 目录</el-text>
              </el-form-item>
            </el-form>
            <template #footer>
              <el-button @click="showNewMemoryFile = false">取消</el-button>
              <el-button type="primary" @click="createMemoryFile">创建</el-button>
            </template>
          </el-dialog>

          <!-- Daily log entry dialog -->
          <el-dialog v-model="showDailyEntry" title="添加今日日志" width="600px">
            <el-input
              v-model="dailyEntryContent"
              type="textarea"
              :rows="10"
              placeholder="记录今天的重要事项、学习心得、待办..."
            />
            <template #footer>
              <el-button @click="showDailyEntry = false">取消</el-button>
              <el-button type="primary" @click="submitDailyEntry">提交</el-button>
            </template>
          </el-dialog>
        </el-tab-pane>

        <!-- Tab: 技能 -->
        <el-tab-pane label="技能" name="skills">
          <SkillStudio :agent-id="agentId" style="height: calc(100vh - 145px);" />
        </el-tab-pane>

        <el-tab-pane label="定时任务" name="cron">
          <el-button type="primary" @click="showCronCreate = true" style="margin-bottom: 16px">
            <el-icon><Plus /></el-icon> 新建任务
          </el-button>
          <el-table :data="cronJobs" stripe>
            <el-table-column prop="name" label="名称" />
            <el-table-column label="调度">
              <template #default="{ row }">{{ row.schedule?.expr }} ({{ row.schedule?.tz }})</template>
            </el-table-column>
            <el-table-column label="最近运行" width="180">
              <template #default="{ row }">
                <template v-if="row.state?.lastRunAtMs">
                  <el-tag :type="row.state?.lastStatus === 'ok' ? 'success' : 'danger'" size="small">
                    {{ row.state?.lastStatus }}
                  </el-tag>
                  <el-text type="info" size="small" style="margin-left: 4px">
                    {{ formatTimestamp(row.state?.lastRunAtMs) }}
                  </el-text>
                </template>
                <el-text v-else type="info" size="small">未运行</el-text>
              </template>
            </el-table-column>
            <el-table-column label="启用" width="80">
              <template #default="{ row }">
                <el-switch v-model="row.enabled" @change="toggleCron(row)" />
              </template>
            </el-table-column>
            <el-table-column label="操作" width="270">
              <template #default="{ row }">
                <template v-if="row.payload?.message === '__MEMORY_CONSOLIDATE__'">
                  <el-tag type="info" size="small" style="margin-right: 8px;">记忆管理</el-tag>
                  <el-button size="small" @click="runCronNow(row)">立即运行</el-button>
                </template>
                <template v-else>
                  <el-button size="small" @click="runCronNow(row)">立即运行</el-button>
                  <el-button size="small" type="info" @click="openCronLogs(row)">日志</el-button>
                  <el-button size="small" type="danger" @click="deleteCron(row)">删除</el-button>
                </template>
              </template>
            </el-table-column>
          </el-table>

          <!-- Create Cron Dialog -->
          <el-dialog v-model="showCronCreate" title="新建定时任务" width="520px">
            <el-form :model="cronForm" label-width="100px">
              <el-form-item label="名称">
                <el-input v-model="cronForm.name" />
              </el-form-item>
              <el-form-item label="Cron 表达式">
                <el-input v-model="cronForm.expr" placeholder="30 3 * * *" />
              </el-form-item>
              <el-form-item label="时区">
                <el-select v-model="cronForm.tz">
                  <el-option label="Asia/Shanghai" value="Asia/Shanghai" />
                  <el-option label="UTC" value="UTC" />
                  <el-option label="America/New_York" value="America/New_York" />
                </el-select>
              </el-form-item>
              <el-form-item label="消息">
                <el-input v-model="cronForm.message" type="textarea" :rows="3" />
              </el-form-item>
              <el-form-item label="启用">
                <el-switch v-model="cronForm.enabled" />
              </el-form-item>
            </el-form>
            <template #footer>
              <el-button @click="showCronCreate = false">取消</el-button>
              <el-button type="primary" @click="createCron">创建</el-button>
            </template>
          </el-dialog>

          <!-- Cron Logs Dialog -->
          <el-dialog v-model="showCronLogs" :title="`执行日志 — ${cronLogsJob?.name}`" width="780px">
            <div style="margin-bottom: 10px; display: flex; align-items: center; gap: 8px;">
              <el-text type="info" size="small">最近 50 条执行记录</el-text>
              <el-button size="small" @click="openCronLogs(cronLogsJob!)" :loading="loadingCronLogs">刷新</el-button>
            </div>
            <el-table :data="cronLogs" stripe size="small" v-loading="loadingCronLogs" max-height="460">
              <el-table-column label="运行时间" width="170">
                <template #default="{ row }">{{ new Date(row.startedAt).toLocaleString('zh-CN') }}</template>
              </el-table-column>
              <el-table-column label="耗时" width="80">
                <template #default="{ row }">
                  <el-text size="small">{{ ((row.endedAt - row.startedAt) / 1000).toFixed(1) }}s</el-text>
                </template>
              </el-table-column>
              <el-table-column label="状态" width="75">
                <template #default="{ row }">
                  <el-tag :type="row.status === 'ok' ? 'success' : 'danger'" size="small">{{ row.status }}</el-tag>
                </template>
              </el-table-column>
              <el-table-column label="推送" width="60">
                <template #default="{ row }">
                  <el-tag v-if="row.announced" type="success" size="small" effect="plain">已推</el-tag>
                  <el-text v-else type="info" size="small">—</el-text>
                </template>
              </el-table-column>
              <el-table-column label="输出 / 错误" min-width="200">
                <template #default="{ row }">
                  <div v-if="row.status === 'error'" style="color: #f56c6c; font-size: 12px; white-space: pre-wrap; max-height: 80px; overflow: auto;">{{ row.error }}</div>
                  <div v-else style="font-size: 12px; color: #606266; white-space: pre-wrap; max-height: 80px; overflow: auto;">{{ row.output || '—' }}</div>
                </template>
              </el-table-column>
            </el-table>
            <el-empty v-if="!loadingCronLogs && cronLogs.length === 0" description="暂无执行记录" />
            <template #footer>
              <el-button @click="showCronLogs = false">关闭</el-button>
            </template>
          </el-dialog>

          <!-- ── 内置心跳 ── -->
          <el-divider />
          <div style="max-width: 640px; margin-top: 8px;">
            <h3 style="margin: 0 0 10px; font-size: 15px;">💓 内置心跳</h3>
            <p style="margin: 0 0 14px; color: #64748b; font-size: 13px;">
              定时向此成员注入心跳 prompt，让 AI 主动检查待办事项、邮件、日历等。<br>
              成员需在工作区创建 <code>HEARTBEAT.md</code> 来声明要检查的内容，否则心跳无实际作用。
            </p>
            <el-form label-width="90px" size="default">
              <el-form-item label="启用心跳">
                <el-switch v-model="heartbeatForm.enabled" />
              </el-form-item>
              <template v-if="heartbeatForm.enabled">
                <el-form-item label="间隔（分钟）">
                  <el-input-number v-model="heartbeatForm.intervalMin" :min="1" :max="1440" style="width: 180px;" />
                  <span style="margin-left:8px; font-size:12px; color:#94a3b8;">默认 30 分钟</span>
                </el-form-item>
                <el-form-item label="Prompt">
                  <el-input
                    v-model="heartbeatForm.prompt"
                    type="textarea"
                    :rows="3"
                    placeholder="留空使用默认 prompt（读取 HEARTBEAT.md，无事则 HEARTBEAT_OK）"
                    style="font-family: monospace; font-size: 12px;"
                  />
                </el-form-item>
              </template>
              <el-form-item label="">
                <el-button type="primary" :loading="heartbeatSaving" @click="saveHeartbeat">
                  保存心跳配置
                </el-button>
                <span v-if="heartbeatSaved" style="margin-left:10px;color:#67c23a;font-size:13px;">✓ 已保存，立即生效</span>
              </el-form-item>
            </el-form>
          </div>
        </el-tab-pane>

        <!-- Tab 7: 渠道 (per-agent channel config) -->
        <el-tab-pane label="渠道" name="channels">
          <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 16px">
            <el-text type="info" size="small">每个 AI 成员独立配置自己的消息通道（如 Telegram Bot Token）</el-text>
            <el-button type="primary" size="small" @click="openAddChannel">
              <el-icon><Plus /></el-icon> 添加消息渠道
            </el-button>
          </div>

          <!-- Channel cards -->
          <div v-for="ch in agentChannelList" :key="ch.id" class="channel-card">
            <div class="channel-card-header">
              <div class="channel-card-left">
                <el-tag size="small" style="margin-right: 8px">{{ ch.type }}</el-tag>
                <span class="channel-card-name">{{ ch.name }}</span>
                <span v-if="ch.config?.botName" class="channel-bot-username">@{{ ch.config.botName }}</span>
                <el-tag
                  :type="ch.status === 'ok' ? 'success' : ch.status === 'error' ? 'danger' : 'info'"
                  size="small" effect="plain" style="margin-left: 8px"
                >{{ ch.status === 'ok' ? '✓ 正常' : ch.status === 'error' ? '✗ 错误' : '未测试' }}</el-tag>
              </div>
              <div class="channel-card-actions">
                <el-switch v-model="ch.enabled" size="small" @change="saveChannels" style="margin-right: 8px" />
                <el-button size="small" @click="testAgentChannel(ch)" :loading="testingChannelId === ch.id">测试连接</el-button>
                <el-button size="small" @click="openEditChannel(ch)">编辑</el-button>
                <el-button size="small" type="danger" plain @click="deleteAgentChannel(ch)">删除</el-button>
              </div>
            </div>

            <!-- Web channel: show public URL -->
            <div v-if="ch.type === 'web'" class="channel-card-body">
              <div class="channel-info-row">
                <span class="channel-info-label">公开地址</span>
                <span class="channel-info-value">
                  <el-link :href="webChatUrl(agentId, ch.id)" target="_blank" type="primary" style="font-size:13px">
                    {{ webChatUrl(agentId, ch.id) }}
                  </el-link>
                  <el-button size="small" link style="margin-left:8px" @click="copyUrl(webChatUrl(agentId, ch.id))">复制</el-button>
                </span>
              </div>
              <div class="channel-info-row">
                <span class="channel-info-label">访问密码</span>
                <span class="channel-info-value">
                  <el-tag size="small" :type="ch.config?.password ? 'warning' : 'info'" effect="plain">
                    {{ ch.config?.password ? '已设置' : '无密码' }}
                  </el-tag>
                </span>
              </div>
            </div>

            <!-- F1 (26.5.16v1): Feishu live status (bot identity + joined chats) -->
            <div v-if="ch.type === 'feishu'" class="channel-card-body">
              <div class="pending-section">
                <div class="pending-section-header" @click="toggleFeishuStatus(ch.id)">
                  <span>🪶 飞书状态</span>
                  <el-tag v-if="feishuStatus[ch.id]?.bot?.name" size="small" type="success" effect="plain" style="margin-left:8px">
                    {{ feishuStatus[ch.id]?.bot?.name }}
                  </el-tag>
                  <el-tag v-if="(feishuStatus[ch.id]?.joinedChats?.length ?? 0) > 0" size="small" type="info" effect="plain" style="margin-left:4px">
                    已加 {{ feishuStatus[ch.id]?.joinedChats?.length }} 群
                  </el-tag>
                  <el-button size="small" link @click.stop="refreshFeishuStatus(ch)" style="margin-left:8px">
                    {{ feishuStatus[ch.id] ? '刷新' : '查看状态' }}
                  </el-button>
                  <el-icon style="margin-left:4px;transition:transform 0.2s" :style="{ transform: expandedFeishuStatus === ch.id ? 'rotate(180deg)' : '' }">
                    <ArrowDown />
                  </el-icon>
                </div>

                <div v-if="expandedFeishuStatus === ch.id" class="pending-list">
                  <div v-if="feishuStatusLoading[ch.id]" style="text-align:center;padding:12px">
                    <el-text type="info" size="small">检测中（约 5 秒）...</el-text>
                  </div>
                  <template v-else-if="feishuStatus[ch.id]">
                    <!-- Bot identity -->
                    <div class="feishu-bot-row" v-if="feishuStatus[ch.id]?.bot?.name">
                      <div class="feishu-bot-avatar">
                        <img v-if="feishuStatus[ch.id]?.bot?.avatarUrl" :src="feishuStatus[ch.id]!.bot.avatarUrl" alt="" />
                        <span v-else>{{ (feishuStatus[ch.id]?.bot?.name || '?').charAt(0) }}</span>
                      </div>
                      <div class="feishu-bot-info">
                        <div class="feishu-bot-name">{{ feishuStatus[ch.id]?.bot?.name }}</div>
                        <div class="feishu-bot-id">{{ feishuStatus[ch.id]?.bot?.openId || ch.config?.appId }}</div>
                        <div>
                          <el-tag v-if="feishuStatus[ch.id]?.published" size="small" type="success">✅ 已上线</el-tag>
                          <el-tag v-else size="small" type="warning">⚠️ 未上线</el-tag>
                        </div>
                      </div>
                    </div>

                    <!-- Joined chats -->
                    <div v-if="(feishuStatus[ch.id]?.joinedChats?.length ?? 0) > 0" class="feishu-chat-list">
                      <div class="feishu-chat-label">已加入的群（{{ feishuStatus[ch.id]?.joinedChats?.length }}）</div>
                      <div v-for="c in (feishuStatus[ch.id]?.joinedChats ?? [])" :key="c.chatId" class="feishu-chat-item">
                        <span style="font-size:14px">{{ c.kind === 'group' ? '👥' : c.kind === 'p2p' ? '👤' : '💬' }}</span>
                        <span class="feishu-chat-name">{{ c.name || c.chatId }}</span>
                        <code style="font-size:10px;color:#94a3b8">{{ c.chatId.slice(0, 12) }}…</code>
                      </div>
                    </div>

                    <!-- Issues -->
                    <div v-if="feishuStatus[ch.id] && !feishuStatus[ch.id]!.ok" class="feishu-issues">
                      <div v-if="(feishuStatus[ch.id]?.permissions?.missing?.length ?? 0) > 0" class="feishu-issue">
                        ⚠️ 缺权限点：
                        <code v-for="s in (feishuStatus[ch.id]?.permissions?.missing ?? [])" :key="s" style="background:#fff7ec;padding:1px 6px;margin-right:4px;border-radius:3px;font-size:11px">{{ s }}</code>
                      </div>
                      <div v-if="!feishuStatus[ch.id]?.events?.subscribed" class="feishu-issue">⚠️ 事件 im.message.receive_v1 未订阅</div>
                      <div v-if="!feishuStatus[ch.id]?.events?.longConnEnabled" class="feishu-issue">⚠️ 长连接未启用</div>
                    </div>
                  </template>
                  <div v-else class="pending-empty">
                    点「查看状态」拉取 Bot 信息 + 已加入群列表
                  </div>
                </div>
              </div>
            </div>

            <!-- Whitelist info (Telegram & Feishu) -->
            <div v-if="ch.type === 'telegram' || ch.type === 'feishu'" class="channel-card-body">
              <div class="channel-info-row">
                <span class="channel-info-label">白名单用户</span>
                <span class="channel-info-value">
                  <template v-if="ch.allowedFromUsers?.length">
                    <el-tag
                      v-for="u in ch.allowedFromUsers"
                      :key="u.id"
                      size="small"
                      closable
                      :disable-transitions="true"
                      style="margin-right: 4px; margin-bottom: 4px"
                      @close="removeAllowed(ch.id, u.id)"
                    >
                      {{ u.username ? '@' + u.username : u.firstName || String(u.id) }}
                      <span style="opacity:0.6;font-size:11px;margin-left:3px">({{ u.id }})</span>
                    </el-tag>
                  </template>
                  <template v-else-if="ch.config?.allowedFrom">
                    <el-tag
                      v-for="uid in ch.config.allowedFrom.split(',')"
                      :key="uid"
                      size="small"
                      closable
                      :disable-transitions="true"
                      style="margin-right: 4px; margin-bottom: 4px"
                      @close="removeAllowed(ch.id, ch.type === 'feishu' ? uid.trim() : Number(uid.trim()))"
                    >{{ uid.trim() }}</el-tag>
                  </template>
                  <el-text v-else type="warning" size="small">
                    {{ ch.type === 'feishu' ? '未设置（配对模式，向用户返回其 Open ID）' : '未设置（配对模式，向用户返回其 ID）' }}
                  </el-text>
                </span>
              </div>

              <!-- Pending users section -->
              <div class="pending-section">
                <div class="pending-section-header" @click="togglePending(ch.id)">
                  <span>待审核用户</span>
                  <el-badge
                    :value="(pendingUsers[ch.id] || []).length"
                    :hidden="!(pendingUsers[ch.id] || []).length"
                    type="warning"
                    style="margin-left: 6px"
                  />
                  <el-button size="small" link @click.stop="loadPendingUsers(ch.id)" style="margin-left: 8px">刷新</el-button>
                  <el-icon style="margin-left: 4px; transition: transform 0.2s" :style="{ transform: expandedPending === ch.id ? 'rotate(180deg)' : '' }">
                    <ArrowDown />
                  </el-icon>
                </div>

                <div v-if="expandedPending === ch.id" class="pending-list">
                  <div v-if="pendingLoading[ch.id]" style="text-align: center; padding: 12px">
                    <el-text type="info" size="small">加载中...</el-text>
                  </div>
                  <template v-else-if="(pendingUsers[ch.id] || []).length">
                    <div v-for="user in pendingUsers[ch.id]" :key="user.id" class="pending-user-row">
                      <div class="pending-user-info">
                        <span class="pending-user-name">{{ user.firstName || '未知' }}</span>
                        <span v-if="user.username" class="pending-user-username">@{{ user.username }}</span>
                        <span class="pending-user-id">ID: {{ user.id }}</span>
                        <el-text type="info" size="small" style="margin-left: 8px">{{ formatRelative(user.lastSeen) }}</el-text>
                      </div>
                      <div class="pending-user-actions">
                        <el-button
                          size="small" type="success" plain
                          @click="allowUser(ch.id, user.id)"
                          :loading="allowingUserId === `${ch.id}-${user.id}`"
                        >加入白名单</el-button>
                        <el-button
                          size="small" type="danger" plain
                          @click="dismissUser(ch.id, user.id)"
                        >忽略</el-button>
                      </div>
                    </div>
                  </template>
                  <div v-else class="pending-empty">
                    <template v-if="ch.type === 'feishu'">
                      暂无待审核用户。让用户向 Bot 发消息，其 Open ID 将出现在此处。
                    </template>
                    <template v-else>
                      暂无待审核用户。让用户向 Bot 发送 /start 即可出现在此处。
                    </template>
                  </div>
                </div>
              </div>
            </div>
          </div>

          <el-empty v-if="!channelsLoading && !agentChannelList.length" description="暂无消息渠道，点击「添加消息渠道」开始配置" :image-size="80" style="margin-top: 40px" />

          <!-- Add/Edit Dialog -->
          <el-dialog v-model="channelDialogVisible" :title="channelEditingId ? '编辑消息渠道' : '添加消息渠道'" width="540px">
            <el-form :model="channelForm" label-width="120px">
              <el-form-item label="类型" required>
                <el-select v-model="channelForm.type" style="width: 100%">
                  <el-option label="💼 企业微信（WeCom）" value="wecom" />
                  <el-option label="🔵 钉钉（DingTalk）" value="dingtalk" />
                  <el-option label="🪶 飞书 / Lark" value="feishu" />
                  <el-option label="🌐 Web 聊天页" value="web" />
                  <el-option label="✈️ Telegram" value="telegram" />
                </el-select>
              </el-form-item>
              <el-form-item label="名称" required>
                <el-input v-model="channelForm.name" placeholder="如：客服 Bot" />
              </el-form-item>

              <!-- Telegram-specific -->
              <template v-if="channelForm.type === 'telegram'">
                <el-form-item label="Bot Token" required>
                  <div style="width:100%">
                    <div style="display:flex;gap:6px;align-items:center">
                      <el-input
                        v-model="channelForm.botToken"
                        type="password"
                        show-password
                        placeholder="从 @BotFather 获取"
                        style="flex:1"
                        :status="tokenCheckState.status === 'error' ? 'error' : tokenCheckState.status === 'ok' ? 'success' : ''"
                      />
                      <el-button
                        size="default"
                        :loading="tokenCheckState.loading"
                        :type="tokenCheckState.status === 'ok' ? 'success' : tokenCheckState.status === 'error' ? 'danger' : 'default'"
                        @click="doCheckToken"
                        :disabled="!channelForm.botToken || ismaskedToken(channelForm.botToken)"
                      >验证</el-button>
                    </div>
                    <!-- Inline feedback -->
                    <div v-if="tokenCheckState.loading" style="margin-top:6px;display:flex;align-items:center;gap:6px;color:#909399;font-size:13px">
                      <el-icon class="is-loading"><Refresh /></el-icon> 正在验证 Token…
                    </div>
                    <div v-else-if="tokenCheckState.status === 'ok'" style="margin-top:6px;color:#67c23a;font-size:13px">
                      <el-icon style="vertical-align:-2px;margin-right:4px"><CircleCheck /></el-icon>Token 有效，Bot 名称：<b>@{{ tokenCheckState.botName }}</b>
                    </div>
                    <div v-else-if="tokenCheckState.status === 'duplicate'" style="margin-top:6px;color:#e6a23c;font-size:13px">
                      <el-icon style="vertical-align:-2px;margin-right:4px"><Warning /></el-icon>此 Token 已被成员「<b>{{ tokenCheckState.usedBy }}</b>」的渠道「{{ tokenCheckState.usedByCh }}」使用
                    </div>
                    <div v-else-if="tokenCheckState.status === 'error'" style="margin-top:6px;color:#f56c6c;font-size:13px">
                      <el-icon style="vertical-align:-2px;margin-right:4px"><CircleClose /></el-icon>{{ tokenCheckState.error }}
                    </div>
                    <div v-else style="margin-top:4px">
                      <el-text type="info" size="small"><el-icon style="vertical-align:-2px;margin-right:4px"><InfoFilled /></el-icon>输入完成后自动验证，也可点右侧「验证」按钮手动触发</el-text>
                    </div>
                  </div>
                </el-form-item>
                <el-form-item label="白名单用户">
                  <el-input v-model="channelForm.allowedFrom" placeholder="填入 Telegram 用户 ID，多个用逗号分隔" />
                  <el-text type="info" size="small" style="display:block;margin-top:4px">
                    <el-icon style="vertical-align:-2px;margin-right:4px"><InfoFilled /></el-icon>留空时 Bot 进入配对模式——向用户返回其 ID，引导联系管理员添加白名单
                  </el-text>
                </el-form-item>
              </template>

              <!-- Web channel -->
              <template v-if="channelForm.type === 'web'">
                <el-form-item v-if="channelEditingId" label="访问链接">
                  <div class="channel-url-preview">
                    <el-icon style="flex-shrink:0;color:#909399"><Link /></el-icon>
                    <span class="channel-url-text">{{ webChatUrl(agentId, channelEditingId) }}</span>
                    <el-button size="small" link @click="copyUrl(webChatUrl(agentId, channelEditingId))">复制</el-button>
                  </div>
                </el-form-item>
                <el-form-item v-if="!channelEditingId" label="访问链接">
                  <div class="channel-url-preview">
                    <el-icon style="flex-shrink:0;color:#909399"><Link /></el-icon>
                    <span class="channel-url-text">{{ webChatUrl(agentId, pendingChannelId) }}</span>
                    <el-tag size="small" type="info" effect="plain">保存后生效</el-tag>
                  </div>
                  <el-text type="info" size="small" style="display:block;margin-top:4px">
                    每个 Web 渠道有独立链接，可同时开放多个入口
                  </el-text>
                </el-form-item>
                <el-form-item label="访问密码">
                  <el-input v-model="channelForm.webPassword" type="password" show-password placeholder="留空则无需密码" />
                </el-form-item>
                <el-form-item label="欢迎语">
                  <el-input v-model="channelForm.webWelcome" placeholder="你好！有什么可以帮你的？" />
                </el-form-item>
                <el-form-item label="页面标题">
                  <el-input v-model="channelForm.webTitle" placeholder="AI 助手" />
                </el-form-item>
              </template>

              <!-- WeCom (企业微信) channel -->
              <template v-if="channelForm.type === 'wecom'">
                <el-form-item label="回调地址">
                  <div class="channel-url-preview">
                    <span class="channel-url-text">{{ enterpriseCallbackUrl('wecom', agentId, channelEditingId || pendingChannelId) }}</span>
                    <el-button size="small" link @click="copyUrl(enterpriseCallbackUrl('wecom', agentId, channelEditingId || pendingChannelId))">复制</el-button>
                  </div>
                </el-form-item>
                <el-form-item label="CorpID" required>
                  <el-input v-model="channelForm.corpId" placeholder="wwxxxxxxxxxxxxxxxx" />
                </el-form-item>
                <el-form-item label="应用 AgentID" required>
                  <el-input v-model="channelForm.wecomAgentId" placeholder="例如 1000002" />
                </el-form-item>
                <el-form-item label="应用 Secret" :required="!channelEditingId">
                  <el-input v-model="channelForm.corpSecret" type="password" show-password placeholder="留空则保持原有密钥" />
                </el-form-item>
                <el-form-item label="回调 Token" :required="!channelEditingId">
                  <el-input v-model="channelForm.wecomToken" type="password" show-password placeholder="企业微信接收消息 Token" />
                </el-form-item>
                <el-form-item label="EncodingAESKey" :required="!channelEditingId">
                  <el-input v-model="channelForm.encodingAESKey" type="password" show-password placeholder="43 位加解密密钥" />
                </el-form-item>
                <el-form-item label="成员白名单">
                  <el-input v-model="channelForm.allowedFrom" placeholder="企微成员 UserID（逗号分隔，留空默认全员可用）" />
                </el-form-item>
              </template>

              <!-- DingTalk (钉钉) channel -->
              <template v-if="channelForm.type === 'dingtalk'">
                <el-form-item label="回调地址">
                  <div class="channel-url-preview">
                    <span class="channel-url-text">{{ enterpriseCallbackUrl('dingtalk', agentId, channelEditingId || pendingChannelId) }}</span>
                    <el-button size="small" link @click="copyUrl(enterpriseCallbackUrl('dingtalk', agentId, channelEditingId || pendingChannelId))">复制</el-button>
                  </div>
                </el-form-item>
                <el-form-item label="AppSecret" :required="!channelEditingId">
                  <el-input v-model="channelForm.appSecret" type="password" show-password placeholder="用于校验钉钉回调 sign 请求头" />
                </el-form-item>
                <el-form-item label="AppKey（可选）">
                  <el-input v-model="channelForm.appId" placeholder="便于标识钉钉应用" />
                </el-form-item>
                <el-form-item label="员工白名单">
                  <el-input v-model="channelForm.allowedFrom" placeholder="钉钉 staffId（逗号分隔，留空默认全员可用）" />
                </el-form-item>
              </template>

              <!-- Feishu channel — F1 (26.5.16v1): wizard launcher -->
              <template v-if="channelForm.type === 'feishu'">
                <!-- 已有凭据时：紧凑表单（编辑场景） -->
                <template v-if="channelEditingId">
                  <el-form-item label="App ID" required>
                    <el-input v-model="channelForm.appId" placeholder="cli_xxxxxxxxxxxxxxxx" />
                  </el-form-item>
                  <el-form-item label="App Secret">
                    <el-input v-model="channelForm.appSecret" type="password" show-password
                              placeholder="留空保持现有；要更换则填新的" />
                  </el-form-item>
                  <el-form-item label="Encrypt Key">
                    <el-input v-model="channelForm.encryptKey" type="password" show-password
                              placeholder="留空保持现有；卡片回调验签使用" />
                  </el-form-item>
                  <el-form-item label="校验令牌">
                    <el-input v-model="channelForm.verificationToken" type="password" show-password
                              placeholder="留空保持现有；URL 校验使用" />
                  </el-form-item>
                  <el-form-item label="白名单用户">
                    <el-input v-model="channelForm.allowedFrom" placeholder="填入用户 Open ID，多个用逗号分隔" />
                    <el-text type="info" size="small" style="display:block;margin-top:4px">
                      留空时进入配对模式——向用户返回其 Open ID
                    </el-text>
                  </el-form-item>
                </template>
                <!-- 新建场景：直接弹向导 -->
                <template v-else>
                  <el-form-item label="">
                    <el-alert type="info" :closable="false">
                      <template #title>
                        🪶 使用向导一键绑定（推荐）
                      </template>
                      <template #default>
                        <div style="margin-top:6px">
                          点下面按钮启动 4 步引导：自动验证凭据、检查权限点、配置事件订阅，全程深链接，最快 30 秒。
                        </div>
                      </template>
                    </el-alert>
                  </el-form-item>
                  <el-form-item label="">
                    <el-button type="primary" @click="feishuWizardOpen = true">
                      🪶 启动飞书绑定向导
                    </el-button>
                    <el-button link @click="useFeishuManualForm = !useFeishuManualForm" style="margin-left:8px">
                      {{ useFeishuManualForm ? '收起手工填写' : '手工填写（高级）' }}
                    </el-button>
                  </el-form-item>
                  <!-- 高级：手工填写 -->
                  <template v-if="useFeishuManualForm">
                    <el-form-item label="App ID" required>
                      <el-input v-model="channelForm.appId" placeholder="cli_xxxxxxxxxxxxxxxx" />
                    </el-form-item>
                    <el-form-item label="App Secret" required>
                      <el-input v-model="channelForm.appSecret" type="password" show-password />
                    </el-form-item>
                    <el-form-item label="Encrypt Key">
                      <el-input v-model="channelForm.encryptKey" type="password" show-password
                                placeholder="使用交互式卡片时必填" />
                    </el-form-item>
                    <el-form-item label="校验令牌">
                      <el-input v-model="channelForm.verificationToken" type="password" show-password
                                placeholder="使用回调 URL 校验时必填" />
                    </el-form-item>
                    <el-form-item label="白名单用户">
                      <el-input v-model="channelForm.allowedFrom" placeholder="可选" />
                    </el-form-item>
                  </template>
                </template>
              </template>

              <el-form-item label="启用">
                <el-switch v-model="channelForm.enabled" />
              </el-form-item>
            </el-form>
            <template #footer>
              <el-button @click="channelDialogVisible = false">取消</el-button>
              <el-button type="primary" @click="saveChannelDialog" :loading="channelSaving">保存</el-button>
            </template>
          </el-dialog>

          <!-- F1 (26.5.16v1): Feishu setup wizard -->
          <el-dialog v-model="feishuWizardOpen" title="🪶 飞书绑定向导" width="720px"
                     :close-on-click-modal="false" destroy-on-close>
            <FeishuSetupWizard
              :default-app-name="`${agent?.name || 'ZyHive'} - 飞书 Bot`"
              @done="onFeishuWizardDone"
              @cancel="feishuWizardOpen = false"
            />
          </el-dialog>
        </el-tab-pane>

        <!-- Tab: 环境变量 -->
        <el-tab-pane label="环境变量" name="env">
          <div style="padding: 20px; max-width: 800px;">
            <div style="margin-bottom: 16px;">
              <h3 style="margin: 0 0 8px 0; font-size: 15px;">环境变量 <span style="font-size:12px;color:#888;font-weight:400;">（仅此成员可见）</span></h3>
              <p style="margin: 0 0 6px; color: #666; font-size: 13px;">
                配置此 AI 成员<strong>私有</strong>的环境变量（如专属的 GitHub Token、微信 AppSecret 等）。<br>
                变量会注入到 bash 工具的执行环境中，<strong>不受系统默认过滤影响</strong>，且<strong>仅对本成员可见</strong>。
              </p>
              <p style="margin: 0; color: #94a3b8; font-size: 12px; background:#1e293b; padding:6px 10px; border-radius:6px; display:inline-block;">
                💡 AI 成员可以通过 <code style="color:#38bdf8">self_set_env</code> 工具自行添加环境变量，无需手动在此页面操作。<br>
                全局共享的 API Key（如 Brave Search）请在左侧「<strong>能力</strong>」板块配置。
              </p>
            </div>

            <!-- Add new env var -->
            <div class="env-add-row" style="display: flex; gap: 8px; margin-bottom: 16px; align-items: flex-start;">
              <el-input
                v-model="newEnvKey"
                placeholder="KEY（如 GITHUB_TOKEN）"
                style="width: 220px; font-family: monospace;"
                size="small"
                @keyup.enter="addEnvVar"
              />
              <el-input
                v-model="newEnvValue"
                placeholder="VALUE"
                style="flex: 1; font-family: monospace;"
                size="small"
                type="password"
                show-password
                @keyup.enter="addEnvVar"
              />
              <el-button size="small" type="primary" @click="addEnvVar" :disabled="!newEnvKey.trim()">
                添加
              </el-button>
            </div>

            <!-- Env vars table -->
            <el-table
              :data="envVarsList"
              size="small"
              style="width: 100%; margin-bottom: 16px;"
              empty-text="暂无环境变量"
            >
              <el-table-column label="KEY" min-width="200">
                <template #default="{ row }">
                  <code style="font-size: 13px;">{{ row.key }}</code>
                </template>
              </el-table-column>
              <el-table-column label="VALUE" min-width="200">
                <template #default="{ row }">
                  <el-input
                    v-model="row.value"
                    type="password"
                    show-password
                    size="small"
                    style="font-family: monospace;"
                    placeholder="（未设置）"
                  />
                </template>
              </el-table-column>
              <el-table-column label="操作" width="80" fixed="right">
                <template #default="{ $index }">
                  <el-button size="small" type="danger" link @click="removeEnvVar($index)">删除</el-button>
                </template>
              </el-table-column>
            </el-table>

            <el-button type="primary" size="small" :loading="envSaving" @click="saveEnvVars">
              保存环境变量
            </el-button>
          </div>
        </el-tab-pane>

        <!-- ── 工具权限 Tab ── -->
        <el-tab-pane label="工具权限" name="toolpolicy">
          <div style="padding: 20px; max-width: 720px;">
            <h3 style="margin: 0 0 6px; font-size: 15px;">工具权限 <span style="font-size:12px;color:#888;font-weight:400;">（仅此成员）</span></h3>
            <p style="margin: 0 0 14px; color: #64748b; font-size: 13px;">
              控制此 AI 成员可使用的工具。<strong>Deny 优先于 Allow</strong>。未设置时继承全局策略。<br>
              支持 group 快捷方式：<code>group:fs</code> <code>group:runtime</code> <code>group:web</code>
              <code>group:memory</code> <code>group:ui</code> <code>group:agent</code>
              <code>group:sessions</code> <code>group:cron</code> <code>group:messaging</code>
            </p>

            <!-- ══ 工具体检（Tool Health）════════════════════════════════════════ -->
            <el-card shadow="never" style="margin-bottom: 16px;">
              <template #header>
                <div style="display:flex;align-items:center;justify-content:space-between;">
                  <span style="font-weight:600;font-size:13px;">🏥 工具体检</span>
                  <el-button size="small" :loading="toolHealthLoading" @click="runToolHealth">
                    <el-icon><Refresh /></el-icon> 检查
                  </el-button>
                </div>
              </template>
              <div v-if="!toolHealth" style="color:#94a3b8;font-size:13px;">
                点击右上「检查」按钮，确认每个工具当前是否可用（含 API Key / 模型支持 / 渠道绑定检查）。
              </div>
              <div v-else>
                <div style="display:flex;gap:12px;margin-bottom:12px;font-size:12px;">
                  <span>共 <b>{{ toolHealth.summary.total }}</b> 个工具</span>
                  <span style="color:#16a34a;">✓ 可用 {{ toolHealth.summary.ready }}</span>
                  <span v-if="toolHealth.summary.blocked > 0" style="color:#d97706;">⚠ 受阻 {{ toolHealth.summary.blocked }}</span>
                </div>

                <!-- P0.5: LLM Provider 实时健康（30s 缓存） -->
                <div v-if="toolHealth.providerHealth" class="th-provider-health" :class="toolHealth.providerHealth.ok ? 'is-ok' : 'is-down'">
                  <div class="th-provider-row">
                    <span class="th-provider-dot">{{ toolHealth.providerHealth.ok ? '🟢' : '🔴' }}</span>
                    <span class="th-provider-name">
                      {{ toolHealth.providerHealth.provider }} / {{ toolHealth.providerHealth.model }}
                    </span>
                    <span v-if="toolHealth.providerHealth.ok" class="th-provider-latency">
                      {{ toolHealth.providerHealth.latencyMs }}ms
                    </span>
                    <span v-else-if="toolHealth.providerHealth.error" class="th-provider-err">
                      {{ toolHealth.providerHealth.error }}
                    </span>
                    <el-button size="small" link style="margin-left:auto;" @click="refreshProviderHealth">
                      <el-icon><Refresh /></el-icon> 重新检测
                    </el-button>
                  </div>
                  <div v-if="!toolHealth.providerHealth.ok" class="th-provider-tip">
                    {{ providerHealthTip(toolHealth.providerHealth) }}
                  </div>
                </div>

                <div v-if="blockedTools.length" style="margin-bottom:10px;">
                  <div style="font-size:12px;color:#92400e;font-weight:600;margin-bottom:6px;">⚠ 需要处理的工具</div>
                  <div v-for="t in blockedTools" :key="t.name" class="th-row th-blocked">
                    <div>
                      <code class="th-name">{{ t.name }}</code>
                      <span class="th-group">{{ t.group }}</span>
                    </div>
                    <div class="th-reason">{{ t.reason }} <span v-if="t.hint" class="th-hint">— {{ t.hint }}</span></div>
                  </div>
                </div>
                <details v-if="readyTools.length" style="font-size:12px;color:#64748b;">
                  <summary style="cursor:pointer;user-select:none;">✓ 已就绪的 {{ readyTools.length }} 个工具（点击展开）</summary>
                  <div style="display:flex;flex-wrap:wrap;gap:4px;margin-top:8px;">
                    <code v-for="t in readyTools" :key="t.name" class="th-tag">{{ t.name }}</code>
                  </div>
                </details>
              </div>
            </el-card>

            <el-form label-width="90px" size="default">
              <el-form-item label="岗位预设">
                <div style="display:flex;gap:6px;flex-wrap:wrap">
                  <el-button size="small" plain @click="applyAgentPolicyPreset('readonly')">🛡️ 只读咨询岗</el-button>
                  <el-button size="small" plain @click="applyAgentPolicyPreset('office')">💼 办公文秘岗</el-button>
                  <el-button size="small" plain @click="applyAgentPolicyPreset('business')">🏢 业务集成岗</el-button>
                  <el-button size="small" plain @click="applyAgentPolicyPreset('coding')">💻 研发运维岗</el-button>
                </div>
              </el-form-item>

              <el-form-item label="Profile">
                <el-select v-model="toolPolicyForm.profile" placeholder="继承全局（不限制）" style="width: 320px;" clearable>
                  <el-option label="full — 全量能力（默认不限制）" value="full" />
                  <el-option label="readonly — 只读咨询（仅读知识库与记忆）" value="readonly" />
                  <el-option label="office — 办公文秘（文档/联网/项目，禁命令）" value="office" />
                  <el-option label="business — 业务集成（含 biz__* / MCP，禁命令）" value="business" />
                  <el-option label="coding — 研发运维（文件+命令+Agent+记忆）" value="coding" />
                  <el-option label="messaging — 仅消息+Sessions" value="messaging" />
                  <el-option label="minimal — 仅 send_message + 记忆" value="minimal" />
                </el-select>
                <span style="margin-left:8px; font-size:12px; color:#94a3b8;">基础白名单，Allow/Deny 在此基础上叠加</span>
              </el-form-item>

              <el-form-item label="Allow">
                <div style="width: 100%">
                  <el-tag
                    v-for="(item, idx) in toolPolicyForm.allow"
                    :key="idx"
                    closable
                    size="small"
                    style="margin: 2px 4px 2px 0;"
                    @close="toolPolicyForm.allow.splice(idx, 1)"
                  >{{ item }}</el-tag>
                  <el-input
                    v-model="toolPolicyAllowInput"
                    size="small"
                    placeholder="输入工具名或 group:xx，回车添加"
                    style="width: 260px; margin-top: 4px;"
                    @keyup.enter="addToolPolicyTag('allow')"
                  >
                    <template #append>
                      <el-button @click="addToolPolicyTag('allow')" size="small">添加</el-button>
                    </template>
                  </el-input>
                </div>
              </el-form-item>

              <el-form-item label="Deny">
                <div style="width: 100%">
                  <el-tag
                    v-for="(item, idx) in toolPolicyForm.deny"
                    :key="idx"
                    closable
                    type="danger"
                    size="small"
                    style="margin: 2px 4px 2px 0;"
                    @close="toolPolicyForm.deny.splice(idx, 1)"
                  >{{ item }}</el-tag>
                  <el-input
                    v-model="toolPolicyDenyInput"
                    size="small"
                    placeholder="输入工具名或 group:xx，回车拒绝"
                    style="width: 260px; margin-top: 4px;"
                    @keyup.enter="addToolPolicyTag('deny')"
                  >
                    <template #append>
                      <el-button @click="addToolPolicyTag('deny')" size="small">添加</el-button>
                    </template>
                  </el-input>
                </div>
              </el-form-item>

              <!-- F-01 (26.5.12v1): Ask (需用户审批) -->
              <el-form-item label="需审批 (Ask)">
                <div style="width: 100%">
                  <el-tag
                    v-for="(item, idx) in toolPolicyForm.ask"
                    :key="'ask-'+idx"
                    closable
                    type="warning"
                    size="small"
                    style="margin: 2px 4px 2px 0;"
                    @close="toolPolicyForm.ask.splice(idx, 1)"
                  >🛡 {{ item }}</el-tag>
                  <el-input
                    v-model="toolPolicyAskInput"
                    size="small"
                    placeholder="输入工具名或 group:xx，回车需人工审批"
                    style="width: 260px; margin-top: 4px;"
                    @keyup.enter="addToolPolicyTag('ask')"
                  >
                    <template #append>
                      <el-button @click="addToolPolicyTag('ask')" size="small">添加</el-button>
                    </template>
                  </el-input>
                  <div style="margin-top: 4px;">
                    <el-button size="small" plain @click="quickAsk('exec')">让 exec 走审批</el-button>
                    <el-button size="small" plain @click="quickAsk('group:runtime')">所有运行时工具审批</el-button>
                    <el-button size="small" plain @click="quickAsk('group:messaging')">所有消息推送审批</el-button>
                  </div>
                  <div style="font-size:11px; color:#94a3b8; margin-top: 4px;">
                    匹配的工具被调用时会阻塞等顶栏铃铛允许/拒绝；5 分钟未决策自动拒绝。
                  </div>
                </div>
              </el-form-item>

              <!-- 快速 preset 按钮 -->
              <el-form-item label="">
                <div style="display:flex; gap:6px; flex-wrap:wrap;">
                  <span style="font-size:12px; color:#94a3b8; align-self:center;">快速 Deny：</span>
                  <el-button size="small" plain @click="quickDeny('group:runtime')">禁用命令执行</el-button>
                  <el-button size="small" plain @click="quickDeny('group:fs')">禁用文件读写</el-button>
                  <el-button size="small" plain @click="quickDeny('exec')">仅禁用 exec</el-button>
                  <el-button size="small" plain type="danger" @click="clearToolPolicy">重置（继承全局）</el-button>
                </div>
              </el-form-item>

              <el-form-item label="">
                <el-button type="primary" :loading="toolPolicySaving" @click="saveToolPolicy">
                  保存权限策略
                </el-button>
                <span v-if="toolPolicySaved" style="margin-left:10px;color:#67c23a;font-size:13px;">✓ 已保存</span>
              </el-form-item>
            </el-form>

            <!-- 当前生效工具预览 -->
            <el-divider />
            <div style="font-size:13px; color:#64748b; margin-bottom:8px;">成员策略预览（最终权限仍受全局策略上限约束）</div>
            <div style="display:flex; flex-wrap:wrap; gap:6px;">
              <el-tag
                v-for="t in toolPolicyPreview"
                :key="t.name"
                :type="t.denied ? 'danger' : 'success'"
                size="small"
                :title="t.denied ? '被 deny 屏蔽' : '可用'"
              >{{ t.name }}</el-tag>
              <span v-if="!toolPolicyPreview.length" style="color:#94a3b8; font-size:12px;">（无预览数据）</span>
            </div>
          </div>
        </el-tab-pane>

      </el-tabs>
    </el-main>
  </el-container>
</template>

<script setup lang="ts">
import { ref, onMounted, computed, watch, nextTick } from 'vue'
import { useRoute } from 'vue-router'
import { ArrowLeft, Plus, EditPen, Refresh, FolderOpened, Document, ArrowDown, Loading } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import SkillStudio from '../components/SkillStudio.vue'
import FeishuSetupWizard from '../components/FeishuSetupWizard.vue'
import type { FeishuProbeResult } from '../api'
import api, { agents as agentsApi, files as filesApi, memoryApi, cron as cronApi, sessions as sessionsApi, relationsApi, memoryConfigApi, agentChannels as agentChannelsApi, agentConversations, models as modelsApi, type AgentInfo, type CronJob, type SessionSummary, type RelationRow, type MemConfig, type MemRunLog, type ChannelEntry, type PendingUser, type ConvEntry, type ChannelSummary, type ModelEntry } from '../api'
import AiChat, { type ChatMsg } from '../components/AiChat.vue'
import WorkspaceChatLayout from '../components/WorkspaceChatLayout.vue'

const route = useRoute()
const agentId = route.params.id as string
const agent = ref<AgentInfo | null>(null)
const activeTab = ref('chat')

// 切到关系 tab 时自动重拉 —— 确保看到"其他成员给自己加的反向关系"
watch(activeTab, (val) => {
  if (val === 'relations') loadRelations()
})
const mobileSessionOpen = ref(false)

// ── Session sidebar ────────────────────────────────────────────────────────
interface SidebarItem {
  id: string
  type: 'panel' | 'channel'
  /** 实际渠道来源："feishu" | "telegram" | "web" | "panel" 等 */
  source: string
  channelType?: string
  label: string
  messageCount: number
  lastAt: number
  tokenEstimate?: number
  _panel?: SessionSummary
  _channel?: ChannelSummary
}

// 规范化 source：把后端返回的 source 字段（或从 session ID 前缀推断）映射为标准值
function normalizeSource(raw: string | undefined, sessionId: string): string {
  const s = (raw || '').toLowerCase()
  if (s === 'feishu' || s === 'telegram' || s === 'web' || s === 'wecom' || s === 'dingtalk') return s
  // 兜底：从 ID 前缀推断（后端老数据可能没 source）
  if (sessionId.startsWith('wecom-')) return 'wecom'
  if (sessionId.startsWith('dingtalk-')) return 'dingtalk'
  if (sessionId.startsWith('feishu-')) return 'feishu'
  if (sessionId.startsWith('tg-')) return 'telegram'
  if (sessionId.startsWith('web-')) return 'web'
  return 'panel'
}

// 当 session 没有 title 时，根据 ID 前缀生成友好标签
function sessionLabelFromId(id: string): string {
  if (id.startsWith('wecom-')) return '企业微信 · ' + id.slice(6, 16)
  if (id.startsWith('dingtalk-')) return '钉钉会话 · ' + id.slice(9, 19)
  if (id.startsWith('feishu-')) {
    const rest = id.slice(7)
    return '飞书聊天 · ' + (rest.length > 10 ? rest.slice(0, 8) + '…' : rest)
  }
  if (id.startsWith('tg-')) return 'Telegram · ' + id.slice(3, 11)
  if (id.startsWith('web-')) return '网页聊天 · ' + id.slice(4, 12)
  return '新对话'
}

// 去掉群聊消息里自动附加的发送者 ID 前缀（形如 "[ou_xxxxx]: 正文" 或 "[userName]: 正文"）
// 这样在侧边栏标题里显示更干净的正文
function cleanTitleForSidebar(raw: string | undefined, source: string): string {
  if (!raw) return ''
  const trimmed = raw.trim()
  // 只对渠道来源的 session 做前缀剥离（面板对话一般不会带 [xxx]:）
  if (source !== 'feishu' && source !== 'telegram') return trimmed
  const m = trimmed.match(/^\[([^\]]{1,60})\]\s*[:：]\s*(.+)$/)
  if (m && m[2]) return m[2].trim()
  return trimmed
}

// source → tag 配置映射（label/type/class）
interface SourceTagCfg { label: string; type: 'primary' | 'success' | 'warning' | 'info' | 'danger'; className: string }
const SOURCE_TAG_PANEL: SourceTagCfg    = { label: '面板', type: 'info',    className: 'tag-panel' }
const SOURCE_TAG_WECOM: SourceTagCfg    = { label: '企微', type: 'success', className: 'tag-wecom' }
const SOURCE_TAG_DINGTALK: SourceTagCfg = { label: '钉钉', type: 'primary', className: 'tag-dingtalk' }
const SOURCE_TAG_FEISHU: SourceTagCfg   = { label: '飞书', type: 'primary', className: 'tag-feishu' }
const SOURCE_TAG_TELEGRAM: SourceTagCfg = { label: 'TG',   type: 'success', className: 'tag-telegram' }
const SOURCE_TAG_WEB: SourceTagCfg      = { label: 'Web',  type: 'warning', className: 'tag-web' }

function sourceTag(source: string): SourceTagCfg {
  switch (source) {
    case 'wecom':    return SOURCE_TAG_WECOM
    case 'dingtalk': return SOURCE_TAG_DINGTALK
    case 'feishu':   return SOURCE_TAG_FEISHU
    case 'telegram': return SOURCE_TAG_TELEGRAM
    case 'web':      return SOURCE_TAG_WEB
    default:         return SOURCE_TAG_PANEL
  }
}
// 渠道主色（用于侧边栏左侧色条与小圆点）
function sourceColor(source: string): string {
  switch (source) {
    case 'wecom':    return '#07c160'
    case 'dingtalk': return '#0089ff'
    case 'feishu':   return '#6366f1'
    case 'telegram': return '#10b981'
    case 'web':      return '#f59e0b'
    default:         return '#94a3b8'
  }
}

const aiChatRef = ref<InstanceType<typeof AiChat>>()
const agentSessions = ref<SessionSummary[]>([])
const allSidebarItems = ref<SidebarItem[]>([])
const selectedItem = ref<SidebarItem | null>(null)
const viewMode = ref<'chat' | 'history' | null>(null)
const historyMessages = ref<ConvEntry[]>([])
const historyLoading = ref(false)
const sessionsLoading = ref(false)
const activeSessionId = ref<string | undefined>()

// 判断当前选中的 session 是否应只读。
// 只读条件:
//   1. type === 'channel' (convlog 存储的访客对话, 没有可续接的 session 上下文)
//   2. source 是飞书/Telegram 等外部客户端渠道 (面板这边发消息也回不到对方客户端)
// 不只读 (可继续对话):
//   - type === 'panel' 且 source === 'panel' 或 'web': 面板自建会话
//     (web 指 'ses-xxx' 前缀的面板内新建会话, 完全可继续)
const EXTERNAL_CHANNEL_SOURCES = ['feishu', 'telegram']
const isReadOnlySession = computed(() => {
  const it = selectedItem.value
  if (!it) return false
  if (it.type === 'channel') return true  // convlog 型访客对话, 只读
  return EXTERNAL_CHANNEL_SOURCES.includes(it.source)
})
const readOnlyReason = computed(() => {
  const it = selectedItem.value
  if (!it) return ''
  if (it.type === 'channel') {
    const src = sourceTag(it.source).label
    return `此对话来自${src}访客链接，仅可查看历史 · 无法在面板内直接回复访客`
  }
  const src = sourceTag(it.source).label
  return `此对话来自${src}客户端，仅可查看历史 · 要回复请前往 ${src} 客户端操作`
})

async function loadSidebarItems() {
  sessionsLoading.value = true
  try {
    const [sesRes, chRes] = await Promise.all([
      sessionsApi.list({ agentId, limit: 50 }),
      agentConversations.list(agentId).catch(() => ({ data: [] as ChannelSummary[] })),
    ])

    const panelItems: SidebarItem[] = (sesRes.data.sessions || [])
      .filter(s => !s.id.startsWith('subagent-') && !s.id.startsWith('goal-') && !s.id.startsWith('__'))
      .map(s => {
        const src = normalizeSource(s.source, s.id)
        const cleanTitle = cleanTitleForSidebar(s.title, src)
        return {
          id: s.id,
          type: 'panel' as const,
          source: src,
          label: cleanTitle || sessionLabelFromId(s.id),
          messageCount: s.messageCount,
          lastAt: typeof s.lastAt === 'string' ? new Date(s.lastAt).getTime() : (s.lastAt || 0),
          tokenEstimate: s.tokenEstimate,
          _panel: s,
        }
      })

    const channelItems: SidebarItem[] = (chRes.data || []).map(ch => ({
      id: ch.channelId,
      type: 'channel' as const,
      source: (ch.channelType || 'web').toLowerCase(),
      channelType: ch.channelType,
      label: ch.channelId,
      messageCount: ch.messageCount,
      lastAt: typeof ch.lastAt === 'string' ? new Date(ch.lastAt).getTime() : (ch.lastAt || 0),
      _channel: ch,
    }))

    allSidebarItems.value = [...panelItems, ...channelItems].sort((a, b) => b.lastAt - a.lastAt)
    agentSessions.value = sesRes.data.sessions || [] // backward compat
  } catch {}
  finally { sessionsLoading.value = false }
}

function isSelectedItem(item: SidebarItem): boolean {
  if (!selectedItem.value) return false
  return selectedItem.value.type === item.type && selectedItem.value.id === item.id
}

async function selectSidebarItem(item: SidebarItem) {
  selectedItem.value = item
  if (item.type === 'panel') {
    // 面板类 session（含 source=feishu/telegram 的 channel-originated session）
    // 统一走 resumeSession：读取完整 session JSONL（含 toolCalls）
    viewMode.value = 'chat'
    activeSessionId.value = item.id
    await nextTick()
    aiChatRef.value?.resumeSession(item.id)
  } else {
    // type === 'channel' 类对话（convlog 存储）—— 把 convlog 转成 ChatMsg 注入到 AiChat 只读展示
    viewMode.value = 'chat'
    historyMessages.value = []
    historyLoading.value = true
    try {
      const res = await agentConversations.messages(agentId, item.id, { limit: 500, offset: 0 })
      const raw = (res.data.messages || []).filter(m => !(m.content || '').trim().startsWith('<task-notification>'))
      historyMessages.value = raw
      // 转成 AiChat 识别的 ChatMsg 结构
      const msgs: ChatMsg[] = raw.map(m => ({
        role: m.role,
        text: m.role === 'user' && m.sender ? `[${m.sender}] ${m.content}` : m.content,
      }))
      await nextTick()
      aiChatRef.value?.loadHistoryMessages(msgs)
    } catch {}
    finally { historyLoading.value = false }
  }
}

function newSession() {
  selectedItem.value = null
  viewMode.value = null
  activeSessionId.value = undefined
  aiChatRef.value?.startNewSession()
}

function onSessionChange(sessionId: string) {
  activeSessionId.value = sessionId
  localStorage.setItem(`zyhive_session_${agentId}`, sessionId)
  setTimeout(loadSidebarItems, 500)
}

function formatRelative(ms: number): string {
  if (!ms) return ''
  const diff = Date.now() - ms
  if (diff < 60_000) return '刚刚'
  if (diff < 3_600_000) return `${Math.floor(diff / 60_000)}分前`
  if (diff < 86_400_000) return `${Math.floor(diff / 3_600_000)}小时前`
  return `${Math.floor(diff / 86_400_000)}天前`
}

// ── @ 其他成员 ─────────────────────────────────────────────────────────────
const showAtPanel   = ref(false)
const atTargetId    = ref('')
const atMessage     = ref('')
const atSending     = ref(false)
const otherAgents   = ref<AgentInfo[]>([])

function toggleAtPanel() {
  showAtPanel.value = !showAtPanel.value
  if (showAtPanel.value && !otherAgents.value.length) loadOtherAgents()
}

async function loadOtherAgents() {
  try {
    const res = await agentsApi.list()
    otherAgents.value = res.data.filter(a => a.id !== agentId)
  } catch {
    otherAgents.value = []
  }
}

function onAtAgentSelect(id: string) {
  // 同步在 AiChat 输入框填入 @AgentName: 前缀（方便用户知道当前 @ 模式）
  const target = otherAgents.value.find(a => a.id === id)
  if (target) {
    aiChatRef.value?.fillInput(`@${target.name}: `)
  }
}

async function sendAtMessage() {
  const targetId = atTargetId.value
  const msg = atMessage.value.trim()
  if (!targetId || !msg) return

  const targetAgent = otherAgents.value.find(a => a.id === targetId)
  const targetName  = targetAgent?.name ?? targetId

  atSending.value = true

  // 在对话区显示「转发」提示气泡
  const forwardBubble: ChatMsg = {
    role: 'user',
    text: `→ 转发给 ${targetName}：\n${msg}`,
  }
  aiChatRef.value?.appendMessage(forwardBubble)

  try {
    const res = await agentsApi.message(targetId, msg, agentId)
    const reply = res.data.response

    // 显示「回复」气泡
    const replyBubble: ChatMsg = {
      role: 'assistant',
      text: `← **${targetName}** 回复：\n\n${reply}`,
    }
    aiChatRef.value?.appendMessage(replyBubble)

    // 清空输入
    atMessage.value = ''
    atTargetId.value = ''
    showAtPanel.value = false
    ElMessage.success(`${targetName} 已回复`)
  } catch (e: any) {
    const errMsg: ChatMsg = {
      role: 'system',
      text: `[失败] 转发失败：${e.response?.data?.error ?? e.message ?? '网络错误'}`,
    }
    aiChatRef.value?.appendMessage(errMsg)
    ElMessage.error('转发失败')
  } finally {
    atSending.value = false
  }
}

// Identity/Soul
const identityContent = ref('')
const soulContent = ref('')
const userProfileContent = ref('')
const userProfilePlaceholder = `# 用户档案

> 这份档案写给服务你的 AI。它会在每次对话开始时被读取。
> 你可以随时修改，只写你愿意让 AI 知道的部分。留空也完全可以。

## 基本
- 称呼：
- 所在地 / 时区：
- 主要语言：

## 沟通偏好
- 回答长度：简洁 / 中等 / 详尽
- 风格：正式 / 轻松 / 直给不啰嗦
- emoji：要 / 不要 / 少量
- 不确定时：直说"不知道" / 给出最佳猜测并标记

## 在做的事 / 长期关心
-

## 禁忌
-`

// ── AI 能力扩展：愿望清单 + 工具体检 ──────────────────────────────────────
interface WishItem { title: string; reason: string; priority: string; createdAt: string }
interface WishlistResp { total: number; wishes: WishItem[] }
const wishlist = ref<WishlistResp | null>(null)
const wishlistLoading = ref(false)
async function loadWishlist() {
  wishlistLoading.value = true
  try {
    const res = await api.get<WishlistResp>(`/agents/${agentId}/wishlist`)
    wishlist.value = res.data
  } catch (e: any) {
    if (e?.response?.status !== 404) {
      ElMessage.error('加载愿望清单失败')
    } else {
      wishlist.value = { total: 0, wishes: [] }
    }
  } finally { wishlistLoading.value = false }
}
function wishPriorityType(p: string): 'danger' | 'warning' | 'info' {
  if (p === 'P0') return 'danger'
  if (p === 'P1') return 'warning'
  return 'info'
}

interface ToolHealthItem { name: string; group: string; ready: boolean; reason: string; hint: string }
interface ProviderHealth {
  provider: string
  model: string
  ok: boolean
  latencyMs: number
  statusCode: number
  error?: string
  checkedAt: string
  cached: boolean
}
interface ToolHealthResp {
  agentId: string
  tools: ToolHealthItem[]
  providerHealth?: ProviderHealth | null
  summary: { total: number; ready: number; blocked: number }
}
const toolHealth = ref<ToolHealthResp | null>(null)
const toolHealthLoading = ref(false)
const blockedTools = computed(() => toolHealth.value?.tools.filter(t => !t.ready) ?? [])
const readyTools = computed(() => toolHealth.value?.tools.filter(t => t.ready) ?? [])
async function runToolHealth(force = false) {
  toolHealthLoading.value = true
  try {
    const url = force
      ? `/agents/${agentId}/tool-health?refresh=1`
      : `/agents/${agentId}/tool-health`
    const res = await api.get<ToolHealthResp>(url)
    toolHealth.value = res.data
  } catch (e: any) {
    ElMessage.error('工具体检失败: ' + (e?.message || '未知错误'))
  } finally { toolHealthLoading.value = false }
}

// P0.5 — re-ping provider bypassing the 30s server cache.
async function refreshProviderHealth() {
  await runToolHealth(true)
}

// P0.5 — user-facing hint based on status code.
function providerHealthTip(ph: ProviderHealth): string {
  if (!ph || ph.ok) return ''
  const code = ph.statusCode
  if (code === 401 || code === 403) return '认证失败 — 请在「模型」页检查 API Key 是否正确。'
  if (code === 429) return 'Provider 侧限流中，稍后重试即可。'
  if (code >= 500) return 'Provider 服务暂时不可用（5xx）— 可能是厂商故障，稍后重试。'
  if (code === 0) return '网络不可达 — 请检查 baseURL 配置和服务器网络。'
  return '未知错误 — 点击「重新检测」尝试刷新。'
}

// Model selector
const modelList = ref<ModelEntry[]>([])
const modelsLoaded = ref(false)
const agentModelId = ref('')
const agentFallbackModelId = ref('')
const agentModelSaving = ref(false)
// 当前选中的模型是否不支持工具调用
const selectedModelNoTools = computed(() => {
  const m = modelList.value.find(m => m.id === agentModelId.value)
  return m ? m.supportsTools === false : false
})

// ── Env Vars ──────────────────────────────────────────────────────────────────
const envVarsList = ref<{ key: string; value: string }[]>([])
const newEnvKey = ref('')
const newEnvValue = ref('')
const envSaving = ref(false)

function loadEnvVars() {
  const env = agent.value?.env || {}
  envVarsList.value = Object.entries(env).map(([key, value]) => ({ key, value }))
}

function addEnvVar() {
  const key = newEnvKey.value.trim()
  if (!key) return
  const existing = envVarsList.value.findIndex(e => e.key === key)
  if (existing >= 0) {
    envVarsList.value[existing]!.value = newEnvValue.value
  } else {
    envVarsList.value.push({ key, value: newEnvValue.value })
  }
  newEnvKey.value = ''
  newEnvValue.value = ''
}

function removeEnvVar(index: number) {
  envVarsList.value.splice(index, 1)
}

async function saveEnvVars() {
  envSaving.value = true
  try {
    const env: Record<string, string> = {}
    for (const { key, value } of envVarsList.value) {
      if (key.trim()) env[key.trim()] = value
    }
    const res = await agentsApi.update(agentId, { env })
    agent.value = res.data
    ElMessage.success('环境变量已保存')
  } catch {
    ElMessage.error('保存失败')
  } finally {
    envSaving.value = false
  }
}

// ── Heartbeat ─────────────────────────────────────────────────────────────────
const heartbeatForm = ref({ enabled: false, intervalMin: 30, prompt: '' })
const heartbeatSaving = ref(false)
const heartbeatSaved = ref(false)

function loadHeartbeat() {
  const hb = agent.value?.heartbeat
  heartbeatForm.value = {
    enabled: hb?.enabled ?? false,
    intervalMin: hb?.intervalMin || 30,
    prompt: hb?.prompt || '',
  }
}

async function saveHeartbeat() {
  heartbeatSaving.value = true
  try {
    const hb = heartbeatForm.value.enabled
      ? {
          enabled: true,
          intervalMin: heartbeatForm.value.intervalMin || 30,
          prompt: heartbeatForm.value.prompt || undefined,
        }
      : null
    const res = await agentsApi.update(agentId, { heartbeat: hb } as any)
    agent.value = res.data
    heartbeatSaved.value = true
    setTimeout(() => { heartbeatSaved.value = false }, 2500)
    ElMessage.success(heartbeatForm.value.enabled ? '心跳已启动' : '心跳已停止')
  } catch {
    ElMessage.error('保存失败')
  } finally {
    heartbeatSaving.value = false
  }
}

// ── Tool Policy ──────────────────────────────────────────────────────────────
const toolPolicyForm = ref<{ profile: string; allow: string[]; deny: string[]; ask: string[] }>({
  profile: '',
  allow: [],
  deny: [],
  ask: [],
})
const toolPolicyAllowInput = ref('')
const toolPolicyDenyInput = ref('')
const toolPolicyAskInput = ref('')
const toolPolicySaving = ref(false)
const toolPolicySaved = ref(false)

// All built-in tool names for preview
const ALL_TOOL_NAMES = [
  'read','write','edit','grep','glob',
  'exec','process','acp_list','acp_spawn',
  'web_fetch','web_search',
  'memory_search',
  'browser_navigate','browser_snapshot','browser_screenshot','browser_click',
  'browser_type','browser_fill','browser_press','browser_hover','browser_scroll',
  'browser_select','browser_eval','browser_wait','browser_tabs','browser_new_tab',
  'browser_switch_tab','browser_close_tab','show_image','image',
  'agent_list','agent_spawn','agent_tasks','agent_kill','agent_result','report_result','report_to_parent',
  'sessions_list','sessions_history','sessions_send','session_rename',
  'cron_list','cron_add','cron_remove','self_schedule',
  'send_message','send_file',
  'self_list_skills','self_install_skill','self_uninstall_skill','self_rename','self_update_soul','self_set_env','self_delete_env','wish_add','wish_list',
  'project_list','project_read','project_write','project_create','project_glob',
  'network_note','chat_note',
]

const TOOL_GROUPS: Record<string, string[]> = {
  'group:fs': ['read','write','edit','grep','glob'],
  'group:runtime': ['exec','process','acp_list','acp_spawn'],
  'group:web': ['web_fetch','web_search'],
  'group:memory': ['memory_search'],
  'group:ui': [
    'browser_navigate','browser_snapshot','browser_screenshot','browser_click',
    'browser_type','browser_fill','browser_press','browser_hover','browser_scroll',
    'browser_select','browser_eval','browser_wait','browser_tabs','browser_new_tab',
    'browser_switch_tab','browser_close_tab','show_image','image',
  ],
  'group:agent': ['agent_list','agent_spawn','agent_tasks','agent_kill','agent_result','report_result','report_to_parent'],
  'group:sessions': ['sessions_list','sessions_history','sessions_send','session_rename'],
  'group:cron': ['cron_list','cron_add','cron_remove','self_schedule'],
  'group:messaging': ['send_message','send_file'],
  'group:self': ['self_list_skills','self_install_skill','self_uninstall_skill','self_rename','self_update_soul','self_set_env','self_delete_env','wish_add','wish_list'],
  'group:project': ['project_list','project_read','project_write','project_create','project_glob'],
  'group:network': ['network_note','chat_note'],
}

const PROFILE_ALLOWLISTS: Record<string, string[] | null> = {
  'full': null,
  'coding': ['read','write','edit','grep','glob','exec','process','acp_list','acp_spawn','agent_list','agent_spawn','agent_tasks','agent_kill','agent_result','report_result','report_to_parent','memory_search','image','web_fetch','web_search'],
  'messaging': ['send_message','send_file','sessions_list','sessions_history','sessions_send','session_rename','memory_search'],
  'minimal': ['send_message','memory_search'],
}

function expandPatterns(patterns: string[]): Set<string> {
  const result = new Set<string>()
  for (const p of patterns) {
    if (p === '*') { ALL_TOOL_NAMES.forEach(n => result.add(n)); continue }
    if (TOOL_GROUPS[p]) { TOOL_GROUPS[p]!.forEach(n => result.add(n)); continue }
    result.add(p.toLowerCase())
  }
  return result
}

const toolPolicyPreview = computed(() => {
  const profile = toolPolicyForm.value.profile
  const allow = toolPolicyForm.value.allow
  const deny = toolPolicyForm.value.deny

  if (!profile && !allow.length && !deny.length) return []

  const baseAllow: Set<string> | null =
    profile && profile !== 'full' && PROFILE_ALLOWLISTS[profile]
      ? new Set(PROFILE_ALLOWLISTS[profile]!)
      : null

  const extraAllow = expandPatterns(allow)
  const denySet = expandPatterns(deny)

  return ALL_TOOL_NAMES.map(name => {
    const denied = denySet.has('*') || denySet.has(name)
    if (denied) return { name, denied: true }
    let allowed = baseAllow === null ? true : baseAllow.has(name)
    if (extraAllow.has('*') || extraAllow.has(name)) allowed = true
    return { name, denied: !allowed }
  })
})

function loadToolPolicy() {
  const p = agent.value?.toolPolicy
  toolPolicyForm.value = {
    profile: p?.profile || '',
    allow: p?.allow ? [...p.allow] : [],
    deny: p?.deny ? [...p.deny] : [],
    ask: p?.ask ? [...p.ask] : [],
  }
}

function applyAgentPolicyPreset(kind: 'readonly' | 'office' | 'business' | 'coding') {
  if (kind === 'readonly') {
    toolPolicyForm.value = { profile: 'readonly', allow: [], deny: ['group:runtime'], ask: [] }
  } else if (kind === 'office') {
    toolPolicyForm.value = { profile: 'office', allow: [], deny: ['group:runtime'], ask: ['send_message'] }
  } else if (kind === 'business') {
    toolPolicyForm.value = { profile: 'business', allow: [], deny: ['group:runtime'], ask: ['group:biz'] }
  } else {
    toolPolicyForm.value = { profile: 'coding', allow: [], deny: [], ask: ['exec'] }
  }
  ElMessage.info('已填充岗位权限预设，点击「保存」生效')
}

function addToolPolicyTag(type: 'allow' | 'deny' | 'ask') {
  const input = type === 'allow'
    ? toolPolicyAllowInput
    : type === 'deny'
      ? toolPolicyDenyInput
      : toolPolicyAskInput
  const val = input.value.trim()
  if (!val) return
  if (!toolPolicyForm.value[type].includes(val)) {
    toolPolicyForm.value[type].push(val)
  }
  input.value = ''
}

function quickDeny(pattern: string) {
  if (!toolPolicyForm.value.deny.includes(pattern)) {
    toolPolicyForm.value.deny.push(pattern)
  }
}

function quickAsk(pattern: string) {
  if (!toolPolicyForm.value.ask.includes(pattern)) {
    toolPolicyForm.value.ask.push(pattern)
  }
}

function clearToolPolicy() {
  toolPolicyForm.value = { profile: '', allow: [], deny: [], ask: [] }
}

async function saveToolPolicy() {
  toolPolicySaving.value = true
  try {
    const policy: any = {}
    if (toolPolicyForm.value.profile) policy.profile = toolPolicyForm.value.profile
    if (toolPolicyForm.value.allow.length) policy.allow = toolPolicyForm.value.allow
    if (toolPolicyForm.value.deny.length) policy.deny = toolPolicyForm.value.deny
    if (toolPolicyForm.value.ask.length)   policy.ask   = toolPolicyForm.value.ask
    const payload = Object.keys(policy).length ? policy : null
    const res = await agentsApi.update(agentId, { toolPolicy: payload } as any)
    agent.value = res.data
    toolPolicySaved.value = true
    setTimeout(() => { toolPolicySaved.value = false }, 2000)
    ElMessage.success('工具权限已保存')
  } catch {
    ElMessage.error('保存失败')
  } finally {
    toolPolicySaving.value = false
  }
}

// Memory config (automatic consolidation)
const memCfg = ref<MemConfig>({
  enabled: false,
  schedule: 'daily',
  keepTurns: 3,
  focusHint: '',
  cronJobId: '',
})
const memCfgSaving = ref(false)
const memConsolidating = ref(false)

async function loadMemConfig() {
  try {
    const res = await memoryConfigApi.getConfig(agentId)
    memCfg.value = res.data
    loadMemLogs()
  } catch {
    // use defaults
  }
}

async function saveMemConfig() {
  memCfgSaving.value = true
  try {
    const res = await memoryConfigApi.setConfig(agentId, memCfg.value)
    memCfg.value = res.data
    ElMessage.success(memCfg.value.enabled ? '自动记忆已开启' : '自动记忆已关闭')
  } catch {
    ElMessage.error('保存失败')
  } finally {
    memCfgSaving.value = false
  }
}

async function consolidateNow() {
  memConsolidating.value = true
  try {
    await memoryConfigApi.consolidate(agentId)
    ElMessage.success('记忆整理已在后台启动（约需10~30秒），稍后自动刷新日志')
    setTimeout(loadMemLogs, 10000) // 10秒后刷新日志
  } catch {
    ElMessage.error('整理失败')
  } finally {
    memConsolidating.value = false
  }
}

// Consolidation run log
const memLogs = ref<MemRunLog[]>([])
const memLogsLoading = ref(false)

async function loadMemLogs() {
  memLogsLoading.value = true
  try {
    const res = await memoryConfigApi.runLog(agentId)
    memLogs.value = res.data || []
  } catch {
    memLogs.value = []
  } finally {
    memLogsLoading.value = false
  }
}

// Memory tree
const memoryTreeData = ref<any[]>([])
const memoryEditPath = ref('')
const memoryEditContent = ref('')
const memorySaving = ref(false)
const memoryFileBreadcrumb = ref<string[]>([])
const showNewMemoryFile = ref(false)
const newMemoryPath = ref('')
const showDailyEntry = ref(false)
const dailyEntryContent = ref('')

// (Workspace tab now uses WorkspaceChatLayout component)

// Relations
const parsedRelations = ref<RelationRow[]>([])
const relationsSaving = ref(false)
const newRelation = ref({ agentId: '', agentName: '', relationType: '平级协作', strength: '常用', desc: '' })

async function loadRelations() {
  try {
    const res = await relationsApi.get(agentId)
    parsedRelations.value = res.data.parsed || []
  } catch {
    parsedRelations.value = []
  }
}

function onRelationAgentChange(id: string) {
  const a = otherAgents.value.find(x => x.id === id)
  newRelation.value.agentName = a ? a.name : id
}

async function addRelation() {
  if (!newRelation.value.agentId) return
  // Avoid duplicate
  const exists = parsedRelations.value.find(r => r.agentId === newRelation.value.agentId)
  if (exists) {
    ElMessage.warning('该成员关系已存在，请先删除再重新添加')
    return
  }
  parsedRelations.value.push({ ...newRelation.value })
  newRelation.value = { agentId: '', agentName: '', relationType: '平级协作', strength: '常用', desc: '' }
  await saveRelations()
}

async function deleteRelation(index: number) {
  parsedRelations.value.splice(index, 1)
  await saveRelations()
}

function serializeRelations(): string {
  if (parsedRelations.value.length === 0) return ''
  const header = '| 成员ID | 成员名称 | 关系类型 | 关系程度 | 说明 |\n|--------|--------|--------|--------|------|'
  const rows = parsedRelations.value
    .map(r => `| ${r.agentId} | ${r.agentName} | ${r.relationType} | ${r.strength} | ${r.desc || ''} |`)
    .join('\n')
  return header + '\n' + rows
}

async function saveRelations() {
  relationsSaving.value = true
  try {
    await relationsApi.put(agentId, serializeRelations())
    // 保存成功后重拉, 同步后端做过的规范化/双向补全等副作用
    await loadRelations()
    ElMessage.success('关系已保存')
  } catch {
    ElMessage.error('保存失败')
  } finally {
    relationsSaving.value = false
  }
}

function avatarColor(id: string): string {
  const colors = ['#409EFF', '#67C23A', '#E6A23C', '#F56C6C', '#909399', '#B45309', '#7C3AED', '#0891B2']
  let hash = 0
  for (let i = 0; i < id.length; i++) hash = id.charCodeAt(i) + ((hash << 5) - hash)
  return colors[Math.abs(hash) % colors.length] ?? '#409EFF'
}

function relationTypeColor(type: string): '' | 'success' | 'warning' | 'info' | 'danger' {
  if (type === '上级') return 'danger'
  if (type === '下级') return ''     // blue = default primary
  if (type === '平级协作') return 'success'
  return 'info'  // 支持
}

function strengthColor(s: string): '' | 'success' | 'warning' | 'info' | 'danger' {
  if (s === '核心') return 'danger'
  if (s === '常用') return 'warning'
  return 'info'
}

// Cron
const cronJobs = ref<CronJob[]>([])
const showCronCreate = ref(false)
const showCronLogs = ref(false)
const cronLogsJob = ref<any>(null)
const cronLogs = ref<any[]>([])
const loadingCronLogs = ref(false)
const cronForm = ref({ name: '', expr: '0 9 * * *', tz: 'Asia/Shanghai', message: '', enabled: true })

function statusType(s?: string) {
  return s === 'running' ? 'success' : s === 'stopped' ? 'danger' : 'info'
}
function statusLabel(s?: string) {
  return s === 'running' ? '运行中' : s === 'stopped' ? '已停止' : '空闲'
}
function formatSize(bytes: number) {
  if (!bytes) return '0 B'
  if (bytes < 1024) return bytes + ' B'
  if (bytes < 1048576) return (bytes / 1024).toFixed(1) + ' KB'
  return (bytes / 1048576).toFixed(1) + ' MB'
}
function formatTimestamp(ms: number) {
  if (!ms) return ''
  return new Date(ms).toLocaleString()
}

// Load agent
// ── Per-agent Channel management ──────────────────────────────────────────
const agentChannelList = ref<ChannelEntry[]>([])
const channelsLoading = ref(false)
const channelDialogVisible = ref(false)
const channelEditingId = ref('')

// F1 (26.5.16v1): Feishu setup wizard state
const feishuWizardOpen = ref(false)
const useFeishuManualForm = ref(false)

// F1 (26.5.16v1): Feishu channel live status (probe result cached per channel id)
const feishuStatus = ref<Record<string, FeishuProbeResult>>({})
const feishuStatusLoading = ref<Record<string, boolean>>({})
const expandedFeishuStatus = ref<string>('')

function toggleFeishuStatus(chId: string) {
  if (expandedFeishuStatus.value === chId) {
    expandedFeishuStatus.value = ''
  } else {
    expandedFeishuStatus.value = chId
    // auto-fetch on first open if not cached
    const ch = agentChannelList.value.find(c => c.id === chId)
    if (ch && !feishuStatus.value[chId]) {
      refreshFeishuStatus(ch)
    }
  }
}

async function refreshFeishuStatus(ch: any) {
  if (!ch?.id) return
  feishuStatusLoading.value[ch.id] = true
  expandedFeishuStatus.value = ch.id
  try {
    const res = await api.get<FeishuProbeResult>(`/agents/${agentId}/channels/${ch.id}/feishu-status`)
    feishuStatus.value[ch.id] = res.data
  } catch (e: any) {
    ElMessage.error('查询失败：' + (e?.message || ''))
  } finally {
    feishuStatusLoading.value[ch.id] = false
  }
}

function onFeishuWizardDone(payload: {
  appId: string
  appSecret: string
  encryptKey: string
  verificationToken: string
  probeResult: FeishuProbeResult
}) {
  // Stuff the validated creds into the channelForm; the existing save flow does the rest.
  channelForm.value.type = 'feishu'
  channelForm.value.appId = payload.appId
  channelForm.value.appSecret = payload.appSecret
  channelForm.value.encryptKey = payload.encryptKey
  channelForm.value.verificationToken = payload.verificationToken
  channelForm.value.enabled = true
  // Auto-derive a friendly name from the bot identity if user didn't set one.
  if (!channelForm.value.name.trim() && payload.probeResult.bot.name) {
    channelForm.value.name = payload.probeResult.bot.name
  }
  feishuWizardOpen.value = false
  // Immediately save — wizard already verified everything end-to-end.
  ElMessage.success('向导验证通过，正在保存...')
  saveChannelDialog()
}
const pendingChannelId = ref('')  // pre-generated id for new web channel
const channelSaving = ref(false)
const testingChannelId = ref('')
const channelForm = ref({
  type: 'wecom',
  name: '',
  enabled: true,
  botToken: '',
  allowedFrom: '',
  webPassword: '',
  webWelcome: '',
  webTitle: '',
  appId: '',
  appSecret: '',
  encryptKey: '',
  verificationToken: '',
  corpId: '',
  corpSecret: '',
  wecomAgentId: '',
  wecomToken: '',
  encodingAESKey: '',
})

// ── Token inline validation ────────────────────────────────────────────────
const tokenCheckState = ref<{
  loading: boolean
  status: '' | 'ok' | 'error' | 'duplicate'
  botName?: string
  usedBy?: string
  usedByCh?: string
  error?: string
}>({ loading: false, status: '' })

let tokenDebounceTimer: ReturnType<typeof setTimeout> | null = null

function ismaskedToken(v: string) {
  return /^\*+$/.test(v)
}

async function doCheckToken() {
  const token = channelForm.value.botToken
  if (!token || ismaskedToken(token)) return
  tokenCheckState.value = { loading: true, status: '' }
  try {
    const res = await agentChannelsApi.checkToken(agentId, token)
    const d = res.data
    if (d.duplicate) {
      tokenCheckState.value = { loading: false, status: 'duplicate', usedBy: d.usedBy, usedByCh: d.usedByCh }
    } else if (d.valid) {
      tokenCheckState.value = { loading: false, status: 'ok', botName: d.botName }
      // Auto-fill name if empty
      if (!channelForm.value.name && d.botName) channelForm.value.name = d.botName
    } else {
      tokenCheckState.value = { loading: false, status: 'error', error: d.error || 'Token 无效' }
    }
  } catch {
    tokenCheckState.value = { loading: false, status: 'error', error: '网络错误，请重试' }
  }
}

// Auto-check when token input stabilises (800ms debounce, min length ~20)
watch(() => channelForm.value.type, (val) => {
  if (!channelEditingId.value) {
    pendingChannelId.value = genChannelId(val)
  }
})

watch(() => channelForm.value.botToken, (val) => {
  // Reset state on change
  tokenCheckState.value = { loading: false, status: '' }
  if (tokenDebounceTimer) clearTimeout(tokenDebounceTimer)
  // Telegram tokens are "botId:hash" — typically 40+ chars; skip short/masked values
  if (!val || ismaskedToken(val) || val.length < 20 || !val.includes(':')) return
  tokenDebounceTimer = setTimeout(doCheckToken, 800)
})

function webChatUrl(aid: string, chId?: string): string {
  return chId
    ? `${window.location.origin}/chat/${aid}/${chId}`
    : `${window.location.origin}/chat/${aid}`
}

function enterpriseCallbackUrl(kind: 'wecom' | 'dingtalk', aid: string, chId: string): string {
  return `${window.location.origin}/${kind}/callback/${aid}/${chId}`
}

function copyUrl(url: string) {
  navigator.clipboard.writeText(url).then(() => ElMessage.success('链接已复制'))
}

async function loadAgentChannels() {
  channelsLoading.value = true
  try {
    const res = await agentChannelsApi.list(agentId)
    agentChannelList.value = res.data || []
  } catch {
    agentChannelList.value = []
  } finally {
    channelsLoading.value = false
  }
}

function genChannelId(type: string) {
  return type + '-' + Date.now().toString(36)
}

function openAddChannel() {
  channelEditingId.value = ''
  const defaultName = agent.value?.name || ''
  pendingChannelId.value = genChannelId('wecom')
  channelForm.value = {
    type: 'wecom',
    name: defaultName,
    enabled: true,
    botToken: '',
    allowedFrom: '',
    webPassword: '',
    webWelcome: '',
    webTitle: '',
    appId: '',
    appSecret: '',
    encryptKey: '',
    verificationToken: '',
    corpId: '',
    corpSecret: '',
    wecomAgentId: '',
    wecomToken: '',
    encodingAESKey: '',
  }
  tokenCheckState.value = { loading: false, status: '' }
  channelDialogVisible.value = true
}

function openEditChannel(row: ChannelEntry) {
  channelEditingId.value = row.id
  channelForm.value = {
    type: row.type,
    name: row.name,
    enabled: row.enabled,
    botToken: row.config?.botToken || '',
    allowedFrom: row.config?.allowedFrom || '',
    webPassword: '',  // password always cleared on edit for security
    webWelcome: row.config?.welcomeMsg || '',
    webTitle: row.config?.title || '',
    appId: row.config?.appId || row.config?.appKey || '',
    appSecret: '',    // secret always cleared on edit for security
    encryptKey: '',
    verificationToken: '',
    corpId: row.config?.corpId || '',
    corpSecret: '',
    wecomAgentId: row.config?.agentId || '',
    wecomToken: '',
    encodingAESKey: '',
  }
  tokenCheckState.value = { loading: false, status: '' }
  channelDialogVisible.value = true
}

async function saveChannelDialog() {
  if (!channelForm.value.name || !channelForm.value.type) {
    ElMessage.warning('请填写名称和类型')
    return
  }
  if (tokenCheckState.value.status === 'duplicate') {
    ElMessage.error(`Bot Token 已被成员「${tokenCheckState.value.usedBy}」使用，请更换`)
    return
  }
  channelSaving.value = true
  try {
    const newConfig: Record<string, string> = {}
    if (channelForm.value.type === 'telegram') {
      if (channelForm.value.botToken) newConfig.botToken = channelForm.value.botToken
      if (channelForm.value.allowedFrom) newConfig.allowedFrom = channelForm.value.allowedFrom
    } else if (channelForm.value.type === 'web') {
      if (channelForm.value.webPassword) newConfig.password = channelForm.value.webPassword
      if (channelForm.value.webWelcome) newConfig.welcomeMsg = channelForm.value.webWelcome
      if (channelForm.value.webTitle) newConfig.title = channelForm.value.webTitle
    } else if (channelForm.value.type === 'feishu') {
      if (channelForm.value.appId) newConfig.appId = channelForm.value.appId
      if (channelForm.value.appSecret) newConfig.appSecret = channelForm.value.appSecret
      if (channelForm.value.encryptKey) newConfig.encryptKey = channelForm.value.encryptKey
      if (channelForm.value.verificationToken) newConfig.verificationToken = channelForm.value.verificationToken
      if (channelForm.value.allowedFrom) newConfig.allowedFrom = channelForm.value.allowedFrom
    } else if (channelForm.value.type === 'wecom') {
      if (channelForm.value.corpId) newConfig.corpId = channelForm.value.corpId
      if (channelForm.value.corpSecret) newConfig.corpSecret = channelForm.value.corpSecret
      if (channelForm.value.wecomAgentId) newConfig.agentId = channelForm.value.wecomAgentId
      if (channelForm.value.wecomToken) newConfig.token = channelForm.value.wecomToken
      if (channelForm.value.encodingAESKey) newConfig.encodingAESKey = channelForm.value.encodingAESKey
      if (channelForm.value.allowedFrom) newConfig.allowedFrom = channelForm.value.allowedFrom
    } else if (channelForm.value.type === 'dingtalk') {
      if (channelForm.value.appSecret) newConfig.appSecret = channelForm.value.appSecret
      if (channelForm.value.appId) newConfig.appKey = channelForm.value.appId
      if (channelForm.value.allowedFrom) newConfig.allowedFrom = channelForm.value.allowedFrom
    }

    if (channelEditingId.value) {
      // Update existing
      const list = agentChannelList.value.map(ch => {
        if (ch.id !== channelEditingId.value) return ch
        return { ...ch, name: channelForm.value.name, type: channelForm.value.type, enabled: channelForm.value.enabled, config: { ...ch.config, ...newConfig } }
      })
      await agentChannelsApi.set(agentId, list)
    } else {
      // Add new
      const newEntry: ChannelEntry = {
        id: pendingChannelId.value || genChannelId(channelForm.value.type),
        name: channelForm.value.name,
        type: channelForm.value.type,
        enabled: channelForm.value.enabled,
        config: newConfig,
        status: 'untested',
      }
      await agentChannelsApi.set(agentId, [...agentChannelList.value, newEntry])
    }
    ElMessage.success(channelForm.value.type === 'web' ? '保存成功，Web 聊天页立即生效' : '保存成功，重启后新渠道生效')
    channelDialogVisible.value = false
    await loadAgentChannels()
  } catch (e: any) {
    ElMessage.error(e.response?.data?.error || '保存失败')
  } finally {
    channelSaving.value = false
  }
}

async function saveChannels() {
  try {
    await agentChannelsApi.set(agentId, agentChannelList.value)
  } catch (e: any) {
    ElMessage.error(e.response?.data?.error || '保存失败')
    await loadAgentChannels() // revert UI state on error
  }
}

async function deleteAgentChannel(row: ChannelEntry) {
  const updated = agentChannelList.value.filter(ch => ch.id !== row.id)
  try {
    await agentChannelsApi.set(agentId, updated)
    agentChannelList.value = updated
    ElMessage.success('已删除')
  } catch {
    ElMessage.error('删除失败')
  }
}

async function testAgentChannel(row: ChannelEntry) {
  testingChannelId.value = row.id
  try {
    const res = await agentChannelsApi.test(agentId, row.id)
    if (res.data.valid) {
      ElMessage.success(res.data.botName ? `测试成功 (@${res.data.botName})` : '测试成功')
    } else {
      ElMessage.error(res.data.error || '测试失败')
    }
    await loadAgentChannels()
  } catch {
    ElMessage.error('测试请求失败')
  } finally {
    testingChannelId.value = ''
  }
}

// ── Pending users (待审核用户) ────────────────────────────────────────────
const pendingUsers = ref<Record<string, PendingUser[]>>({})
const pendingLoading = ref<Record<string, boolean>>({})
const expandedPending = ref<string>('')
const allowingUserId = ref('')

async function loadPendingUsers(chId: string) {
  pendingLoading.value[chId] = true
  try {
    const res = await agentChannelsApi.listPending(agentId, chId)
    pendingUsers.value[chId] = res.data || []
  } catch {
    pendingUsers.value[chId] = []
  } finally {
    pendingLoading.value[chId] = false
  }
}

function togglePending(chId: string) {
  if (expandedPending.value === chId) {
    expandedPending.value = ''
  } else {
    expandedPending.value = chId
    loadPendingUsers(chId)
  }
}

async function allowUser(chId: string, userId: number | string) {
  allowingUserId.value = `${chId}-${userId}`
  try {
    await agentChannelsApi.allowUser(agentId, chId, userId)
    ElMessage.success(`用户 ${userId} 已加入白名单`)
    await loadPendingUsers(chId)
    await loadAgentChannels() // refresh allowedFrom display
  } catch {
    ElMessage.error('操作失败')
  } finally {
    allowingUserId.value = ''
  }
}

async function dismissUser(chId: string, userId: number | string) {
  try {
    await agentChannelsApi.dismissUser(agentId, chId, userId)
    ElMessage.success('已忽略')
    await loadPendingUsers(chId)
  } catch {
    ElMessage.error('操作失败')
  }
}

async function removeAllowed(chId: string, userId: number | string) {
  try {
    await ElMessageBox.confirm(
      `确定将用户 ${userId} 从白名单中移除？移除后该用户将无法使用此 Bot。`,
      '移除白名单',
      { confirmButtonText: '确认移除', cancelButtonText: '取消', type: 'warning' }
    )
  } catch {
    return // user cancelled
  }
  try {
    await agentChannelsApi.removeAllowed(agentId, chId, userId)
    ElMessage.success(`用户 ${userId} 已从白名单移除`)
    await loadAgentChannels()
  } catch {
    ElMessage.error('操作失败')
  }
}

onMounted(async () => {
  try {
    const res = await agentsApi.get(agentId)
    agent.value = res.data
  } catch {
    ElMessage.error('加载 Agent 失败')
  }
  loadIdentityFiles()
  loadModels()
  loadWishlist()
  loadRelations()
  loadOtherAgents()
  loadMemConfig()
  loadCron()
  loadAgentChannels()
  loadEnvVars()
  loadHeartbeat()
  loadToolPolicy()
  await loadSidebarItems()

  // Handle ?tab=<name> query param (e.g. from CronView "查看" button)
  const tabParam = route.query.tab as string | undefined
  if (tabParam) activeTab.value = tabParam

  // Handle ?resumeSession=<id> query param (from ChatsView 继续对话 button)
  const resumeId = route.query.resumeSession as string | undefined
  const savedSessionId = !resumeId ? localStorage.getItem(`zyhive_session_${agentId}`) : null
  const sessionToLoad = resumeId || savedSessionId || null
  if (sessionToLoad) {
    const panelItem = allSidebarItems.value.find(item => item.type === 'panel' && item.id === sessionToLoad)
    if (panelItem) {
      await selectSidebarItem(panelItem)
    } else {
      // Session not in list yet (new), still resume it
      activeSessionId.value = sessionToLoad
      viewMode.value = 'chat'
      await new Promise(r => setTimeout(r, 100))
      aiChatRef.value?.resumeSession(sessionToLoad)
    }
  }
})

// Identity files
async function loadIdentityFiles() {
  try {
    const [id, soul] = await Promise.all([
      filesApi.read(agentId, 'IDENTITY.md'),
      filesApi.read(agentId, 'SOUL.md'),
    ])
    identityContent.value = id.data?.content || ''
    soulContent.value = soul.data?.content || ''
  } catch {}
  // user-profile.md 可能不存在，单独 try 不阻塞 identity/soul 加载
  try {
    const up = await filesApi.read(agentId, 'memory/core/user-profile.md')
    userProfileContent.value = up.data?.content || ''
  } catch {
    userProfileContent.value = ''
  }
  loadMemoryTree()
}

async function saveFile(name: string, content: string) {
  try {
    await filesApi.write(agentId, name, content)
    ElMessage.success(`${name} 已保存`)
  } catch {
    ElMessage.error(`保存 ${name} 失败`)
  }
}

// 保存用户档案到 memory/core/user-profile.md
// 空白 = 不创建文件（saveFile 空串也会写空文件，这里不额外优化，保持一致）
async function saveUserProfile() {
  try {
    await filesApi.write(agentId, 'memory/core/user-profile.md', userProfileContent.value || '')
    // 空白保存不弹提示（用户可能只是 blur 聚焦切换）
    if (userProfileContent.value) {
      ElMessage.success('用户档案已保存')
    }
  } catch {
    ElMessage.error('保存用户档案失败')
  }
}

async function loadModels() {
  try {
    const res = await modelsApi.list()
    // 过滤掉 provider API Key 已测试失败的模型
    modelList.value = (res.data || []).filter((m: ModelEntry) => m.providerStatus !== 'error')
    if (agent.value?.modelId) {
      agentModelId.value = agent.value.modelId
    } else {
      const matched = modelList.value.find(m => m.provider + '/' + m.model === agent.value?.model || m.id === agent.value?.model)
      agentModelId.value = matched?.id || ''
    }
    agentFallbackModelId.value = agent.value?.fallbackModelId || ''
  } catch {
    modelList.value = []
  } finally {
    modelsLoaded.value = true
  }
}

// 当前 agent 绑定的模型是否指向了 error 状态的 provider（用于在对话页顶部显示警告条）
const currentModelUnavailable = computed(() => {
  if (!agent.value?.modelId) return null
  // modelList 已经过滤掉了 error provider，所以 modelList 找不到 = error
  const inList = modelList.value.find(m => m.id === agent.value!.modelId)
  if (inList) return null
  // 检查是否只是"没有模型配置"（未设置 modelId）—— 这种 AiChat 已有 no-model 引导
  if (modelList.value.length === 0) return null
  return {
    modelId: agent.value.modelId,
    reason: '当前成员绑定的 AI 模型 API Key 已失效，请在「模型配置」页重新测试或更换 Key 后再继续对话',
  }
})

async function saveAgentModel() {
  if (!agentModelId.value) return
  agentModelSaving.value = true
  try {
    const res = await agentsApi.update(agentId, {
      modelId: agentModelId.value,
      fallbackModelId: agentFallbackModelId.value || '',
    })
    agent.value = res.data
    ElMessage.success('模型与容灾设置已更新')
  } catch {
    ElMessage.error('更新失败')
  } finally {
    agentModelSaving.value = false
  }
}

// Memory tree functions
async function loadMemoryTree() {
  try {
    const res = await memoryApi.tree(agentId)
    memoryTreeData.value = res.data || []
  } catch {
    memoryTreeData.value = []
  }
}

async function handleMemoryNodeClick(data: any) {
  if (data.isDir) return
  memoryEditPath.value = data.path
  memoryFileBreadcrumb.value = data.path.split('/')
  try {
    const res = await memoryApi.readFile(agentId, data.path)
    memoryEditContent.value = res.data?.content || ''
  } catch {
    memoryEditContent.value = '(无法读取)'
  }
}

async function saveMemoryFile() {
  if (!memoryEditPath.value) return
  memorySaving.value = true
  try {
    await memoryApi.writeFile(agentId, memoryEditPath.value, memoryEditContent.value)
    ElMessage.success('记忆文件已保存')
    loadMemoryTree()
  } catch {
    ElMessage.error('保存失败')
  } finally {
    memorySaving.value = false
  }
}

async function createMemoryFile() {
  const p = newMemoryPath.value.trim()
  if (!p) { ElMessage.warning('请输入路径'); return }
  try {
    await memoryApi.writeFile(agentId, p, `# ${p.split('/').pop()?.replace('.md', '') || 'New File'}\n\n`)
    ElMessage.success('文件已创建')
    showNewMemoryFile.value = false
    newMemoryPath.value = ''
    loadMemoryTree()
    // Open the new file
    memoryEditPath.value = p
    memoryFileBreadcrumb.value = p.split('/')
    memoryEditContent.value = `# ${p.split('/').pop()?.replace('.md', '') || 'New File'}\n\n`
  } catch {
    ElMessage.error('创建失败')
  }
}

async function submitDailyEntry() {
  const content = dailyEntryContent.value.trim()
  if (!content) { ElMessage.warning('请输入内容'); return }
  try {
    await memoryApi.dailyLog(agentId, content)
    ElMessage.success('日志已添加')
    showDailyEntry.value = false
    dailyEntryContent.value = ''
    loadMemoryTree()
  } catch {
    ElMessage.error('添加失败')
  }
}

// Cron
async function loadCron() {
  try {
    // Only load this agent's own cron jobs
    const res = await cronApi.list(agentId)
    cronJobs.value = res.data || []
  } catch {}
}

async function createCron() {
  try {
    await cronApi.create({
      name: cronForm.value.name,
      enabled: cronForm.value.enabled,
      agentId: agentId,  // bind to this agent
      schedule: { kind: 'cron', expr: cronForm.value.expr, tz: cronForm.value.tz },
      payload: { kind: 'agentTurn', message: cronForm.value.message },
      delivery: { mode: 'announce' },
    } as any)
    ElMessage.success('任务创建成功')
    showCronCreate.value = false
    loadCron()
  } catch (e: any) {
    ElMessage.error(e.response?.data?.error || '创建失败')
  }
}

async function toggleCron(job: any) {
  try {
    await cronApi.update(job.id, job)
  } catch {
    ElMessage.error('更新失败')
  }
}

async function runCronNow(job: any) {
  try {
    await cronApi.run(job.id)
    ElMessage.success('已触发运行')
    setTimeout(loadCron, 2000)
  } catch {
    ElMessage.error('运行失败')
  }
}

async function deleteCron(job: any) {
  try {
    await cronApi.delete(job.id)
    ElMessage.success('已删除')
    loadCron()
  } catch {
    ElMessage.error('删除失败')
  }
}

async function openCronLogs(job: any) {
  cronLogsJob.value = job
  showCronLogs.value = true
  loadingCronLogs.value = true
  try {
    const res = await cronApi.runs(job.id)
    cronLogs.value = (res.data || []).slice().reverse()
  } catch {
    ElMessage.error('获取日志失败')
    cronLogs.value = []
  } finally {
    loadingCronLogs.value = false
  }
}

// ── Conv Log Management (legacy refs kept for ChatsView compat) ──────────────








</script>

<style scoped>
.agent-detail {
  min-height: 100vh;
  background: #fafafa;
}

/* ── 愿望清单 + 工具体检 ───────────────────────────────────────────────── */
.wish-item {
  padding: 10px 12px;
  border-radius: 8px;
  background: #fafbfc;
  border: 1px solid #ececec;
  margin-bottom: 8px;
  transition: border-color .15s;
}
.wish-item:hover { border-color: #c7d2fe; }
.wish-head { display: flex; align-items: center; gap: 8px; margin-bottom: 4px; flex-wrap: wrap; }
.wish-title { font-weight: 600; font-size: 13px; color: #1e293b; }
.wish-pri { font-size: 10px !important; }
.wish-time { font-size: 11px; color: #94a3b8; margin-left: auto; }
.wish-reason { font-size: 13px; color: #475569; line-height: 1.6; }

.th-row {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 8px 12px;
  border-radius: 6px;
  margin-bottom: 6px;
  font-size: 12px;
}
.th-blocked { background: #fffbeb; border: 1px solid #fcd34d; }
.th-name { font-family: monospace; font-weight: 600; color: #334155; }
.th-group { font-size: 11px; color: #94a3b8; margin-left: 6px; }
.th-reason { color: #92400e; }
.th-hint { color: #64748b; font-style: italic; }
.th-tag {
  font-size: 11px;
  padding: 2px 8px;
  background: #f1f5f9;
  color: #475569;
  border-radius: 4px;
  font-family: monospace;
}

/* P0.5 Provider live health */
.th-provider-health {
  padding: 10px 12px;
  border-radius: 6px;
  margin-bottom: 12px;
  border: 1px solid transparent;
}
.th-provider-health.is-ok {
  background: #f0fdf4;
  border-color: #bbf7d0;
}
.th-provider-health.is-down {
  background: #fef2f2;
  border-color: #fecaca;
}
.th-provider-row {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 12px;
}
.th-provider-dot { font-size: 11px; }
.th-provider-name {
  font-family: monospace;
  font-weight: 600;
  color: #334155;
}
.th-provider-latency {
  color: #059669;
  font-size: 11px;
  padding: 1px 8px;
  background: #ecfdf5;
  border-radius: 10px;
}
.th-provider-err {
  color: #b91c1c;
  font-size: 12px;
}
.th-provider-tip {
  margin-top: 6px;
  font-size: 11px;
  color: #991b1b;
  padding-left: 20px;
}

/* 统一 Tab 里 el-card 的边框 + 阴影（避免多层嵌套造成"线条乱") */
.agent-detail :deep(.el-card) {
  border: 1px solid #ececec !important;
  box-shadow: none !important;
  border-radius: 8px;
  transition: border-color .15s;
}
.agent-detail :deep(.el-card:hover) {
  border-color: #d1d5db !important;
}
.agent-detail :deep(.el-card__header) {
  background: #fafbfc;
  border-bottom: 1px solid #ececec;
  padding: 10px 16px;
  font-size: 13px;
}
.detail-header {
  background: #fff;
  border-bottom: 1px solid #ececec;
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 20px;
  box-shadow: 0 1px 2px rgba(0,0,0,0.02);
}
.header-left {
  display: flex;
  align-items: center;
  gap: 12px;
}
.header-left h2 { margin: 0; }

/* Chat */
.chat-container {
  display: flex;
  flex-direction: column;
  height: 600px;
}
.chat-messages {
  flex: 1;
  overflow-y: auto;
  padding: 16px;
  background: #fafafa;
  border-radius: 8px;
}
.chat-msg {
  display: flex;
  margin-bottom: 12px;
}
.chat-msg.user {
  justify-content: flex-end;
}
.chat-msg.assistant, .chat-msg.tool {
  justify-content: flex-start;
}
.msg-bubble {
  max-width: 70%;
  padding: 10px 14px;
  border-radius: 12px;
  font-size: 14px;
  line-height: 1.6;
}
.chat-msg.user .msg-bubble {
  background: #409EFF;
  color: #fff;
  border-bottom-right-radius: 4px;
}
.chat-msg.assistant .msg-bubble {
  background: #fff;
  border: 1px solid #ececec;
  border-bottom-left-radius: 4px;
}
.chat-msg.tool .msg-bubble {
  background: #f0f9eb;
  border: 1px solid #e1f3d8;
  width: 100%;
  max-width: 100%;
}
.tool-block { font-size: 13px; }
.tool-result { white-space: pre-wrap; font-size: 12px; max-height: 200px; overflow-y: auto; }
.cursor { animation: blink 1s infinite; color: #409EFF; }
@keyframes blink { 0%,100% { opacity: 1 } 50% { opacity: 0 } }

/* Typing indicator */
.typing-indicator {
  display: flex;
  gap: 4px;
  padding: 4px 0;
}
.typing-indicator span {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: #909399;
  animation: typing 1.4s infinite;
}
.typing-indicator span:nth-child(2) { animation-delay: 0.2s; }
.typing-indicator span:nth-child(3) { animation-delay: 0.4s; }
@keyframes typing {
  0%, 100% { opacity: 0.3; transform: scale(0.8); }
  50% { opacity: 1; transform: scale(1); }
}

.chat-input {
  padding: 12px 0 0;
}
.msg-text :deep(code) {
  background: rgba(0,0,0,0.06);
  padding: 2px 4px;
  border-radius: 3px;
  font-size: 13px;
}

/* Memory timeline */
.memory-card {
  cursor: pointer;
}
.memory-card:hover {
  border-color: #409EFF;
}

/* Chat + Session sidebar layout */
.chat-layout {
  display: flex;
  gap: 0;
  height: calc(100vh - 145px);
  overflow: hidden;
}

.session-sidebar {
  width: 240px;
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  border-right: 1px solid #ececec;
  background: #fafafa;
  overflow: hidden;
}

.session-sidebar-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 10px 14px 8px;
  flex-shrink: 0;
}

.sidebar-title {
  font-size: 12px;
  font-weight: 600;
  color: #64748b;
  letter-spacing: 0.3px;
  text-transform: uppercase;
}

.session-list {
  flex: 1;
  overflow-y: auto;
  padding: 6px 8px;
}

/* 极简 session item: 左侧 2px 渠道色条 + 标题 + 小字元数据 */
.session-item {
  position: relative;
  padding: 8px 10px 8px 12px;
  border-radius: 6px;
  cursor: pointer;
  margin-bottom: 1px;
  transition: background 0.12s;
  border-left: 2px solid transparent;
}
.session-item::before {
  content: '';
  position: absolute;
  left: 0;
  top: 10px;
  bottom: 10px;
  width: 2px;
  border-radius: 2px;
  background: var(--src-color, transparent);
  opacity: 0.55;
  transition: opacity 0.15s;
}
.session-item:hover {
  background: rgba(0, 0, 0, 0.035);
}
.session-item:hover::before { opacity: 1; }
.session-item.active {
  background: rgba(99, 102, 241, 0.08);
}
.session-item.active::before { opacity: 1; width: 3px; }
.session-item.active .session-item-title { color: #1e293b; font-weight: 600; }

.session-item-title {
  font-size: 13px;
  color: #334155;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  line-height: 1.4;
  margin-bottom: 3px;
}

.session-item-meta {
  display: flex;
  align-items: center;
  gap: 5px;
  font-size: 11px;
  color: #94a3b8;
}
.session-src-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  flex-shrink: 0;
}
.session-item-src-text { font-weight: 500; color: #64748b; }
.session-meta-dot { opacity: 0.4; }

.session-empty {
  text-align: center;
  color: #c0c4cc;
  font-size: 12px;
  padding: 20px 0;
}
/* (极简设计: session-source-tag 和 session-item-time 由新 meta 行替代) */
.session-item-time { font-size: 11px; color: #94a3b8; }

/* Chat area & history loading overlay */
.chat-area {
  flex: 1;
  overflow: hidden;
  position: relative;
}
.history-loading-overlay {
  position: absolute;
  inset: 0;
  background: rgba(250, 250, 250, 0.85);
  backdrop-filter: blur(2px);
  z-index: 5;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  font-size: 13px;
  color: #64748b;
}

/* @ 其他成员面板 */
.at-panel {
  flex-shrink: 0;
  padding: 8px 10px 12px;
  background: transparent;
}
.at-toggle-btn {
  width: 100%;
  justify-content: flex-start;
  color: #64748b !important;
  font-size: 12px;
  border: 1px dashed #cbd5e1 !important;
  background: transparent !important;
}
.at-toggle-btn:hover {
  color: #6366f1 !important;
  border-color: #a5b4fc !important;
  background: rgba(99,102,241,0.04) !important;
}

.at-icon {
  font-weight: 700;
  color: #409eff;
  margin-right: 2px;
  font-size: 13px;
}

.at-form {
  margin-top: 8px;
}

/* Relations tab */
.relations-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.relation-card {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding: 10px 12px;
  border: 1px solid #ececec;
  border-radius: 8px;
  background: #fafafa;
}
.relation-avatar {
  width: 36px;
  height: 36px;
  border-radius: 50%;
  display: flex;
  align-items: center;
  justify-content: center;
  color: #fff;
  font-weight: 700;
  font-size: 14px;
  flex-shrink: 0;
}
.relation-info {
  flex: 1;
  min-width: 0;
}
.relation-name {
  font-weight: 600;
  font-size: 14px;
  color: #303133;
  margin-bottom: 4px;
}
.relation-tags {
  display: flex;
  gap: 6px;
  margin-bottom: 4px;
}
.relation-desc {
  font-size: 12px;
  color: #606266;
  line-height: 1.5;
}

/* Channel cards */
/* F1 (26.5.16v1): Feishu live status panel */
.feishu-bot-row {
  display: flex;
  gap: 12px;
  align-items: center;
  padding: 8px 4px 12px;
}
.feishu-bot-avatar {
  width: 44px; height: 44px;
  border-radius: 50%;
  background: #6366f1; color: #fff;
  display: flex; align-items: center; justify-content: center;
  font-size: 18px; font-weight: 600;
  overflow: hidden; flex-shrink: 0;
}
.feishu-bot-avatar img { width: 100%; height: 100%; object-fit: cover; }
.feishu-bot-info { flex: 1; }
.feishu-bot-name { font-size: 14px; font-weight: 600; }
.feishu-bot-id { font-size: 11px; color: #94a3b8; font-family: ui-monospace, monospace; margin: 2px 0 4px; }
.feishu-chat-list { padding: 6px 4px; }
.feishu-chat-label { font-size: 11px; font-weight: 600; color: #64748b; margin-bottom: 4px; }
.feishu-chat-item {
  display: flex; align-items: center; gap: 6px;
  padding: 4px 0; font-size: 13px;
  border-bottom: 1px solid #f1f5f9;
}
.feishu-chat-name { flex: 1; }
.feishu-issues { padding: 6px 4px; }
.feishu-issue {
  background: #fff7ec; border: 1px solid #fde68a;
  border-radius: 4px; padding: 4px 8px;
  margin: 4px 0; font-size: 12px; color: #92400e;
}

.channel-card {
  border: 1px solid #ececec;
  border-radius: 8px;
  margin-bottom: 16px;
  overflow: hidden;
}
.channel-card-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 12px 16px;
  background: #fafafa;
  border-bottom: 1px solid #f0f0f0;
}
.channel-card-left {
  display: flex;
  align-items: center;
}
.channel-card-name {
  font-weight: 600;
  font-size: 14px;
  color: #303133;
}
.channel-bot-username {
  font-size: 12px;
  color: #409eff;
  margin-left: 6px;
}
.channel-card-actions {
  display: flex;
  align-items: center;
  gap: 4px;
}
.channel-card-body {
  padding: 12px 16px;
}
.channel-info-row {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  margin-bottom: 12px;
}
.channel-info-label {
  font-size: 12px;
  color: #909399;
  width: 72px;
  flex-shrink: 0;
  padding-top: 2px;
}
.channel-info-value {
  flex: 1;
}
.channel-url-preview {
  display: flex;
  align-items: center;
  gap: 8px;
  background: #f5f7fa;
  border: 1px solid #ececec;
  border-radius: 6px;
  padding: 7px 10px;
  width: 100%;
}
.channel-url-text {
  flex: 1;
  font-size: 12px;
  color: #409eff;
  word-break: break-all;
  font-family: monospace;
}
.pending-section {
  border: 1px solid #ececec;
  border-radius: 6px;
  overflow: hidden;
}
.pending-section-header {
  display: flex;
  align-items: center;
  padding: 8px 12px;
  background: #f5f7fa;
  cursor: pointer;
  font-size: 13px;
  color: #606266;
  user-select: none;
}
.pending-section-header:hover {
  background: #ebedf0;
}
.pending-list {
  padding: 8px 0;
}
.pending-user-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 8px 12px;
  border-bottom: 1px solid #f5f7fa;
}
.pending-user-row:last-child {
  border-bottom: none;
}
.pending-user-info {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: 1;
}
.pending-user-name {
  font-weight: 600;
  font-size: 13px;
  color: #303133;
}
.pending-user-username {
  font-size: 12px;
  color: #409eff;
}
.pending-user-id {
  font-size: 11px;
  color: #909399;
  background: #f5f7fa;
  padding: 1px 6px;
  border-radius: 4px;
}
.pending-user-actions {
  display: flex;
  gap: 4px;
}
.pending-empty {
  padding: 16px 12px;
  text-align: center;
  font-size: 12px;
  color: #c0c4cc;
}

/* ── Conversation Log Drawer ─────────────────────────────────────────── */
.conv-drawer-body {
  display: flex;
  flex-direction: column;
  height: 100%;
  padding: 0 4px;
}
.conv-msg-list {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.conv-msg-item {
  display: flex;
  flex-direction: column;
  max-width: 90%;
}
.conv-msg-user {
  align-self: flex-end;
  align-items: flex-end;
}
.conv-msg-assistant {
  align-self: flex-start;
  align-items: flex-start;
}
.conv-msg-meta {
  display: flex;
  gap: 6px;
  align-items: center;
  margin-bottom: 4px;
  font-size: 11px;
  color: #909399;
}
.conv-msg-role {
  font-weight: 600;
}
.conv-msg-sender {
  color: #409eff;
}
.conv-msg-time {
  color: #c0c4cc;
}
.conv-msg-content {
  padding: 8px 12px;
  border-radius: 8px;
  font-size: 13px;
  line-height: 1.5;
  white-space: pre-wrap;
  word-break: break-word;
}
.conv-msg-user .conv-msg-content {
  background: #409eff;
  color: #fff;
}
.conv-msg-assistant .conv-msg-content {
  background: #f4f4f5;
  color: #303133;
}
.conv-msg-empty {
  text-align: center;
  color: #c0c4cc;
  padding: 32px 0;
  font-size: 13px;
}

/* ─── New header elements ──────────────────────────────────────────────── */
.detail-title-block { display: flex; flex-direction: column; gap: 0; min-width: 0; }
.detail-title { margin: 0; font-size: 15px; font-weight: 600; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.detail-model-mobile { display: none; font-size: 11px; color: #909399; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; max-width: 160px; }
.detail-model-desktop { }

/* ─── Mobile session toggle ─────────────────────────────────────────────── */
.mobile-session-toggle { display: none; }
.session-count-badge {
  background: #ececec;
  color: #606266;
  font-size: 11px;
  border-radius: 8px;
  padding: 0 5px;
  margin-left: 4px;
}

/* ─── Mobile ─────────────────────────────────────────────────────────────── */
@media (max-width: 768px) {
  /* ── Detail header ─────────────────────────────────────────────────────── */
  .detail-header { padding: 0 10px !important; height: 50px !important; }
  .header-left { gap: 6px; }
  .detail-title { font-size: 14px; max-width: 110px; }
  .detail-model-mobile { display: block; }
  .detail-model-desktop { display: none; }

  /* ── Tabs: horizontal scroll ───────────────────────────────────────────── */
  /* Tabs header: mobile 水平滚动 */
  :deep(.el-tabs__header) { overflow: hidden; }
  :deep(.el-tabs__nav-scroll) {
    overflow-x: auto !important;
    -webkit-overflow-scrolling: touch;
    scrollbar-width: none;
  }
  :deep(.el-tabs__nav-scroll::-webkit-scrollbar) { display: none; }
  :deep(.el-tabs__nav-wrap) { overflow: visible !important; }
  :deep(.el-tabs__nav-wrap::after) { display: none !important; }
  :deep(.el-tabs__nav) { white-space: nowrap !important; }
  :deep(.el-tabs__item) {
    padding: 0 10px !important;
    font-size: 12px !important;
    height: 36px !important;
    line-height: 36px !important;
    white-space: nowrap;
  }
  :deep(.el-tab-pane) { padding: 0 !important; }

  /* ── Tabs: 极简样式（不用 border-card, 去掉重复边框） ─────────────────── */
  .agent-tabs :deep(.el-tabs__header) {
    margin: 0 !important;
    border-bottom: 1px solid #ececec !important;
    background: #fff !important;
  }
  .agent-tabs :deep(.el-tabs__nav-wrap::after) { display: none !important; }
  .agent-tabs :deep(.el-tabs__item) {
    color: #64748b !important;
    font-size: 13px;
    height: 40px !important;
    line-height: 40px !important;
    padding: 0 18px !important;
    transition: color 0.15s;
  }
  .agent-tabs :deep(.el-tabs__item:hover) { color: #334155 !important; }
  .agent-tabs :deep(.el-tabs__item.is-active) {
    color: #3b82f6 !important;
    font-weight: 600;
  }
  .agent-tabs :deep(.el-tabs__active-bar) {
    background: #3b82f6 !important;
    height: 2px !important;
  }
  .agent-tabs :deep(.el-tabs__content) {
    padding: 16px 20px !important;
    background: #fafafa;
  }
  /* 对话 tab 是全屏聊天布局, 不要 padding */
  .agent-tabs :deep(.el-tab-pane[aria-labelledby*="chat"]),
  .agent-tabs :deep(.el-tab-pane[aria-labelledby*="workspace"]) {
    padding: 0 !important;
  }
  /* 实际上 Element Plus tabs 不会给单 pane 加 aria-label,
     对话/工作区 pane 内部自己用 chat-layout / WorkspaceChatLayout
     已经 height: calc() 撑满,加 padding 会漏出来.
     改用更简单的 override: 对话 pane 内直接占满 */
  .agent-tabs :deep(#pane-chat),
  .agent-tabs :deep(#pane-workspace) {
    padding: 0 !important;
    margin: -16px -20px !important;
    height: calc(100vh - 145px);
  }

  /* ── Page layout ───────────────────────────────────────────────────────── */
  .agent-detail :deep(.el-main) { padding: 0 !important; overflow: hidden; }
  :deep(.el-main) { padding: 0 !important; }

  /* ── 对话 Tab ──────────────────────────────────────────────────────────── */
  .chat-layout { flex-direction: column; height: calc(100vh - 108px); }

  .mobile-session-toggle {
    display: flex;
    align-items: center;
    gap: 6px;
    width: 100%;
    padding: 8px 12px;
    background: #f5f7fa;
    border: none;
    border-bottom: 1px solid #ececec;
    font-size: 13px;
    color: #606266;
    cursor: pointer;
    flex-shrink: 0;
  }
  .mobile-session-toggle:active { background: #ecf5ff; }

  .session-sidebar {
    width: 100% !important;
    border-right: none !important;
    border-bottom: 1px solid #ececec;
    max-height: 0;
    overflow: hidden;
    transition: max-height 0.25s ease;
    flex-shrink: 0;
    flex: none !important;
  }
  .session-sidebar.mobile-session-open {
    max-height: 220px;
    overflow-y: auto;
  }
  .chat-area { flex: 1; min-height: 0; overflow: hidden; }

  /* ── 工作区 / 技能 Tab height ──────────────────────────────────────────── */
  :deep(.workspace-chat-layout),
  :deep(.skill-studio) {
    height: calc(100vh - 160px) !important;
  }

  /* ── 身份 & 灵魂 Tab ───────────────────────────────────────────────────── */
  :deep(.el-form-item) { flex-direction: column; margin-bottom: 12px; }
  :deep(.el-form-item__label) { width: auto !important; text-align: left !important; font-size: 13px; padding-bottom: 4px; }
  :deep(.el-form-item__content) { margin-left: 0 !important; }
  :deep(.el-select) { width: 100% !important; }
  :deep(.el-input) { max-width: 100% !important; }

  /* ── 渠道 Tab ──────────────────────────────────────────────────────────── */
  .channel-card-header { flex-direction: column; align-items: flex-start; gap: 8px; }
  .channel-card-actions { flex-wrap: wrap; gap: 6px; width: 100%; }
  .channel-card-actions .el-button { flex: 1; min-width: 0; font-size: 12px; }
  .channel-info-row { flex-direction: column; gap: 2px; }
  .channel-info-value { word-break: break-all; }

  /* ── 定时任务 / 环境变量 Tab ────────────────────────────────────────────── */
  :deep(.el-table) { font-size: 12px; }
  :deep(.el-table__body-wrapper) { overflow-x: auto !important; }
  :deep(.el-table th) { font-size: 12px; padding: 6px 0; }
  :deep(.el-table td) { padding: 6px 0; }

  /* Env var input row: stack on mobile */
  .env-add-row { flex-direction: column !important; gap: 6px !important; }
  .env-add-row .el-input { width: 100% !important; }

  /* ── 关系 Tab ──────────────────────────────────────────────────────────── */
  .rel-item { flex-wrap: wrap; gap: 6px; }

  /* ── 记忆 Tab ──────────────────────────────────────────────────────────── */
  .memory-header { flex-wrap: wrap; gap: 8px; }

  /* ── General ───────────────────────────────────────────────────────────── */
  .agent-header { flex-wrap: wrap; gap: 8px; }
  :deep(.el-card) { margin-bottom: 12px; }
  :deep(.el-card__body) { padding: 12px !important; }
  :deep(.el-card__header) { padding: 10px 12px !important; }
}
</style>
