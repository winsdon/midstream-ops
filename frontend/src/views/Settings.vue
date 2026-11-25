<template>
  <div class="space-y-5">
    <!-- Tab 切换 -->
    <div class="flex items-center justify-between">
      <div class="flex rounded-lg bg-gray-100 p-0.5 dark:bg-dark-800">
        <button
          v-for="tab in tabs" :key="tab.key"
          class="flex items-center gap-1.5 rounded-md px-4 py-1.5 text-sm font-medium transition-colors"
          :class="activeTab === tab.key ? 'bg-white text-primary-700 shadow-sm dark:bg-dark-700 dark:text-primary-300' : 'text-gray-500'"
          @click="activeTab = tab.key"
        >
          <Icon :name="tab.icon" size="sm" />
          {{ t(tab.label) }}
        </button>
      </div>
      <button class="btn btn-primary text-sm" :disabled="saving" @click="save">
        {{ saving ? t('common.loading') : t('settings.save') }}
      </button>
    </div>

    <div v-if="loading" class="flex h-40 items-center justify-center"><LoadingState /></div>

    <!-- ===== 自动化与策略 ===== -->
    <template v-else-if="activeTab === 'strategy'">
      <p class="text-sm text-gray-500 dark:text-dark-400">{{ t('settings.strategyDesc') }}</p>

      <!-- 本站连接（独立保存，不走顶部「保存配置」） -->
      <SelfConnectionPanel />

      <!-- 数据刷新频率 -->
      <div class="card p-5">
        <div class="flex items-center justify-between gap-4">
          <div class="flex items-start gap-3">
            <div class="mt-0.5 flex h-9 w-9 flex-shrink-0 items-center justify-center rounded-xl bg-primary-50 text-primary-600 dark:bg-primary-900/30 dark:text-primary-300">
              <Icon name="refresh" size="md" />
            </div>
            <div>
              <p class="font-medium text-gray-900 dark:text-white">{{ t('settings.refreshTitle') }}</p>
              <p class="mt-0.5 text-xs text-gray-500 dark:text-dark-400">{{ t('settings.refreshDesc') }}</p>
            </div>
          </div>
          <ToggleSwitch v-model="strategy.refresh_enabled" />
        </div>
        <div v-if="strategy.refresh_enabled" class="mt-4 flex items-center gap-3 border-t border-gray-100 pt-4 dark:border-dark-800">
          <label class="text-sm text-gray-600 dark:text-dark-300">{{ t('settings.refreshInterval') }}</label>
          <input
            v-model.number="refreshIntervalMinutes" type="number" min="1" step="1"
            class="input !w-24 !py-1.5 text-sm"
          />
          <span class="text-sm text-gray-500">{{ t('settings.minutes') }}</span>
          <span class="text-xs text-gray-400">{{ t('settings.refreshMin') }}</span>
        </div>
      </div>

      <!-- 余额预警 -->
      <div class="card p-5">
        <div class="flex items-center justify-between gap-4">
          <div class="flex items-start gap-3">
            <div class="mt-0.5 flex h-9 w-9 flex-shrink-0 items-center justify-center rounded-xl bg-amber-50 text-amber-600 dark:bg-amber-900/30 dark:text-amber-300">
              <Icon name="exclamationTriangle" size="md" />
            </div>
            <div>
              <p class="font-medium text-gray-900 dark:text-white">{{ t('settings.balanceAlertTitle') }}</p>
              <p class="mt-0.5 text-xs text-gray-500 dark:text-dark-400">{{ t('settings.balanceAlertDesc') }}</p>
              <p v-if="!strategy.refresh_enabled" class="mt-1.5 flex items-center gap-1 text-xs text-primary-600 dark:text-primary-400">
                <Icon name="infoCircle" size="sm" /> {{ t('settings.needRefreshHint') }}
              </p>
            </div>
          </div>
          <ToggleSwitch v-model="strategy.balance_alert_enabled" />
        </div>

        <div v-if="strategy.balance_alert_enabled" class="mt-4 space-y-4 border-t border-gray-100 pl-12 pt-4 dark:border-dark-800">
          <!-- 触发金额 -->
          <div>
            <label class="input-label">{{ t('settings.triggerAmount') }}</label>
            <div class="relative max-w-xs">
              <span class="absolute left-3 top-1/2 -translate-y-1/2 text-sm text-gray-400">¥</span>
              <input
                v-model.number="strategy.default_balance_threshold"
                type="number" min="0" step="0.01"
                class="input !pl-7"
              />
            </div>
            <p class="mt-1 text-xs text-gray-400">{{ t('settings.triggerAmountHint') }}</p>
          </div>

          <!-- 持续偏低提醒间隔 -->
          <div>
            <label class="input-label">{{ t('settings.remindHours') }}</label>
            <div class="flex items-center gap-2">
              <input
                v-model.number="strategy.balance_remind_hours"
                type="number" min="0" step="1"
                class="input !w-24 !py-1.5 text-sm"
              />
              <span class="text-sm text-gray-500">{{ t('settings.remindHoursUnit') }}</span>
            </div>
            <p class="mt-1 text-xs text-gray-400">{{ t('settings.remindHoursHint') }}</p>
          </div>

          <!-- 通知渠道多选 -->
          <div>
            <label class="input-label">
              {{ t('settings.notifyChannels') }}
            </label>
            <!-- 上游可在站点设置里单独选渠道（默认飞书），这里是没选渠道的上游的兜底，故不强制 -->
            <NotifyChannelPicker v-model="strategy.balance_notify_channels" :options="availableChannels" />
          </div>

          <!-- 自定义文案 -->
          <div>
            <label class="input-label">{{ t('settings.customTemplate') }}</label>
            <div class="mb-1.5 flex flex-wrap items-center gap-1.5">
              <button
                v-for="v in balanceVars" :key="v.key"
                type="button"
                class="rounded bg-primary-50 px-1.5 py-0.5 font-mono text-xs text-primary-700 transition-colors hover:bg-primary-100 dark:bg-primary-900/30 dark:text-primary-300"
                :title="t('settings.clickToInsert')"
                @click="insertVar('balance', v.key)"
              >{{ v.key }}</button>
              <span class="text-xs text-gray-400">{{ t('settings.varsHint') }}</span>
            </div>
            <textarea
              ref="balanceTemplateRef"
              v-model="strategy.balance_template"
              rows="3"
              :placeholder="defaultBalanceTemplate"
              class="input resize-none font-mono !text-xs"
            ></textarea>
          </div>
        </div>
      </div>

      <!-- 上游充值对账（只对登记的充值；异常每天 09:00 汇总，推送渠道同余额预警） -->
      <div class="card p-5">
        <div class="flex items-center justify-between gap-4">
          <div class="flex items-start gap-3">
            <div class="mt-0.5 flex h-9 w-9 flex-shrink-0 items-center justify-center rounded-xl bg-red-50 text-red-600 dark:bg-red-900/30 dark:text-red-300">
              <Icon name="shield" size="md" />
            </div>
            <div>
              <p class="font-medium text-gray-900 dark:text-white">{{ t('settings.reconcileTitle') }}</p>
              <p class="mt-0.5 text-xs text-gray-500 dark:text-dark-400">{{ t('settings.reconcileDesc') }}</p>
            </div>
          </div>
          <ToggleSwitch v-model="strategy.reconcile_enabled" />
        </div>
        <div v-if="strategy.reconcile_enabled" class="mt-4 grid grid-cols-1 gap-4 border-t border-gray-100 pt-4 sm:grid-cols-2 dark:border-dark-700">
          <div>
            <label class="input-label">{{ t('settings.reconcileTolerance') }}</label>
            <div class="flex items-center gap-2">
              <span class="text-sm text-gray-500">¥</span>
              <input
                v-model.number="strategy.reconcile_tolerance_cny"
                type="number" min="0.01" step="0.01"
                class="input !w-28 !py-1.5 text-sm"
              />
            </div>
            <p class="mt-1 text-xs text-gray-400">{{ t('settings.reconcileToleranceHint') }}</p>
          </div>
          <div>
            <label class="input-label">{{ t('settings.reconcileInterval') }}</label>
            <div class="flex items-center gap-2">
              <input
                v-model.number="strategy.reconcile_interval_hours"
                type="number" min="1" max="24" step="1"
                class="input !w-24 !py-1.5 text-sm"
              />
              <span class="text-sm text-gray-500">{{ t('settings.reconcileIntervalUnit') }}</span>
            </div>
            <p class="mt-1 text-xs text-gray-400">{{ t('settings.reconcileIntervalHint') }}</p>
          </div>
        </div>
      </div>

      <!-- 倍率变更预警 -->
      <div class="card p-5">
        <div class="flex items-center justify-between gap-4">
          <div class="flex items-start gap-3">
            <div class="mt-0.5 flex h-9 w-9 flex-shrink-0 items-center justify-center rounded-xl bg-violet-50 text-violet-600 dark:bg-violet-900/30 dark:text-violet-300">
              <Icon name="trendingUp" size="md" />
            </div>
            <div>
              <p class="font-medium text-gray-900 dark:text-white">{{ t('settings.rateAlertTitle') }}</p>
              <p class="mt-0.5 text-xs text-gray-500 dark:text-dark-400">{{ t('settings.rateAlertDesc') }}</p>
            </div>
          </div>
          <ToggleSwitch v-model="strategy.rate_alert_enabled" />
        </div>

        <div v-if="strategy.rate_alert_enabled" class="mt-4 space-y-4 border-t border-gray-100 pl-12 pt-4 dark:border-dark-800">
          <div>
            <label class="input-label">
              {{ t('settings.notifyChannels') }}
              <span class="text-red-500">*</span>
            </label>
            <NotifyChannelPicker v-model="strategy.rate_notify_channels" :options="availableChannels" />
          </div>

          <div>
            <label class="input-label">{{ t('settings.customTemplate') }}</label>
            <div class="mb-1.5 flex flex-wrap items-center gap-1.5">
              <button
                v-for="v in rateVars" :key="v.key"
                type="button"
                class="rounded bg-primary-50 px-1.5 py-0.5 font-mono text-xs text-primary-700 transition-colors hover:bg-primary-100 dark:bg-primary-900/30 dark:text-primary-300"
                :title="t('settings.clickToInsert')"
                @click="insertVar('rate', v.key)"
              >{{ v.key }}</button>
            </div>
            <textarea
              ref="rateTemplateRef"
              v-model="strategy.rate_template"
              rows="2"
              :placeholder="defaultRateTemplate"
              class="input resize-none font-mono !text-xs"
            ></textarea>
          </div>
        </div>
      </div>

      <!-- 授信额度预警 -->
      <div class="card p-5">
        <div class="flex items-center justify-between gap-4">
          <div class="flex items-start gap-3">
            <div class="mt-0.5 flex h-9 w-9 flex-shrink-0 items-center justify-center rounded-xl bg-emerald-50 text-emerald-600 dark:bg-emerald-900/30 dark:text-emerald-300">
              <Icon name="creditCard" size="md" />
            </div>
            <div>
              <p class="font-medium text-gray-900 dark:text-white">{{ t('settings.creditAlertTitle') }}</p>
              <p class="mt-0.5 text-xs text-gray-500 dark:text-dark-400">{{ t('settings.creditAlertDesc') }}</p>
            </div>
          </div>
          <ToggleSwitch v-model="strategy.credit_alert_enabled" />
        </div>

        <div v-if="strategy.credit_alert_enabled" class="mt-4 space-y-4 border-t border-gray-100 pl-12 pt-4 dark:border-dark-800">
          <!-- 记账驱动而非定时轮询，与前两类告警的触发方式不同，这里明说一句 -->
          <p class="flex items-start gap-1.5 rounded-lg bg-amber-50 px-3 py-2 text-xs text-amber-700 dark:bg-amber-900/20 dark:text-amber-300">
            <Icon name="infoCircle" size="sm" class="mt-px flex-shrink-0" />
            <span>{{ t('settings.creditAlertHint') }}</span>
          </p>

          <div>
            <label class="input-label">
              {{ t('settings.notifyChannels') }}
              <span class="text-red-500">*</span>
            </label>
            <NotifyChannelPicker v-model="strategy.credit_notify_channels" :options="availableChannels" required />
          </div>

          <div>
            <label class="input-label">{{ t('settings.customTemplate') }}</label>
            <div class="mb-1.5 flex flex-wrap items-center gap-1.5">
              <button
                v-for="v in creditVars" :key="v.key"
                type="button"
                class="rounded bg-primary-50 px-1.5 py-0.5 font-mono text-xs text-primary-700 transition-colors hover:bg-primary-100 dark:bg-primary-900/30 dark:text-primary-300"
                :title="t('settings.clickToInsert')"
                @click="insertVar('credit', v.key)"
              >{{ v.key }}</button>
            </div>
            <textarea
              ref="creditTemplateRef"
              v-model="strategy.credit_template"
              rows="2"
              :placeholder="defaultCreditTemplate"
              class="input resize-none font-mono !text-xs"
            ></textarea>
          </div>
        </div>
      </div>

      <!-- 客户线上余额预警 -->
      <div class="card p-5">
        <div class="flex items-center justify-between gap-4">
          <div class="flex items-start gap-3">
            <div class="mt-0.5 flex h-9 w-9 flex-shrink-0 items-center justify-center rounded-xl bg-amber-50 text-amber-600 dark:bg-amber-900/30 dark:text-amber-300">
              <Icon name="exclamationTriangle" size="md" />
            </div>
            <div>
              <p class="font-medium text-gray-900 dark:text-white">{{ t('settings.userBalanceAlertTitle') }}</p>
              <p class="mt-0.5 text-xs text-gray-500 dark:text-dark-400">{{ t('settings.userBalanceAlertDesc') }}</p>
            </div>
          </div>
          <ToggleSwitch v-model="strategy.user_balance_alert_enabled" />
        </div>

        <div v-if="strategy.user_balance_alert_enabled" class="mt-4 space-y-4 border-t border-gray-100 pl-12 pt-4 dark:border-dark-800">
          <p class="flex items-start gap-1.5 rounded-lg bg-amber-50 px-3 py-2 text-xs text-amber-700 dark:bg-amber-900/20 dark:text-amber-300">
            <Icon name="infoCircle" size="sm" class="mt-px flex-shrink-0" />
            <span>{{ t('settings.userBalanceAlertHint') }}</span>
          </p>

          <div>
            <label class="input-label">{{ t('settings.userBalanceTriggerAmount') }}</label>
            <div class="relative max-w-xs">
              <span class="absolute left-3 top-1/2 -translate-y-1/2 text-sm text-gray-400">$</span>
              <input
                v-model.number="strategy.default_user_balance_threshold"
                type="number" min="0" step="0.01"
                class="input !pl-7"
              />
            </div>
            <p class="mt-1 text-xs text-gray-400">{{ t('settings.userBalanceTriggerHint') }}</p>
          </div>

          <div>
            <label class="input-label">
              {{ t('settings.notifyChannels') }}
              <span class="text-red-500">*</span>
            </label>
            <NotifyChannelPicker v-model="strategy.user_balance_notify_channels" :options="availableChannels" required />
          </div>

          <div>
            <label class="input-label">{{ t('settings.customTemplate') }}</label>
            <div class="mb-1.5 flex flex-wrap items-center gap-1.5">
              <button
                v-for="v in userBalanceVars" :key="v.key"
                type="button"
                class="rounded bg-primary-50 px-1.5 py-0.5 font-mono text-xs text-primary-700 transition-colors hover:bg-primary-100 dark:bg-primary-900/30 dark:text-primary-300"
                :title="t('settings.clickToInsert')"
                @click="insertVar('userBalance', v.key)"
              >{{ v.key }}</button>
            </div>
            <textarea
              ref="userBalanceTemplateRef"
              v-model="strategy.user_balance_template"
              rows="2"
              :placeholder="defaultUserBalanceTemplate"
              class="input resize-none font-mono !text-xs"
            ></textarea>
          </div>
        </div>
      </div>
    </template>

    <!-- ===== 通知与渠道 ===== -->
    <template v-else-if="activeTab === 'notify'">
      <p class="text-sm text-gray-500 dark:text-dark-400">{{ t('settings.notifyDesc') }}</p>

      <!-- 监控后台地址：通知卡片的「在监控后台查看」按钮（随顶部保存一起提交到策略设置） -->
      <div class="card p-5">
        <p class="font-medium text-gray-900 dark:text-white">{{ t('settings.consoleUrlTitle') }}</p>
        <p class="mt-0.5 text-xs text-gray-500 dark:text-dark-400">{{ t('settings.consoleUrlDesc') }}</p>
        <input v-model.trim="strategy.console_url" class="input mt-3" :placeholder="t('settings.consoleUrlPlaceholder')" />
      </div>

      <!-- 钉钉 -->
      <div class="card p-5">
        <div class="flex items-center justify-between gap-4">
          <div>
            <p class="font-medium text-gray-900 dark:text-white">{{ t('settings.dingtalk') }}</p>
            <p class="mt-0.5 text-xs text-gray-500 dark:text-dark-400">{{ t('settings.dingtalkDesc') }}</p>
          </div>
          <div class="flex items-center gap-3">
            <button class="btn btn-secondary text-xs" :disabled="testing === 'dingtalk'" @click="test('dingtalk')">
              {{ testing === 'dingtalk' ? t('common.loading') : t('settings.testSend') }}
            </button>
            <ToggleSwitch v-model="channels.dingtalk.enabled" />
          </div>
        </div>
        <div v-if="channels.dingtalk.enabled" class="mt-4 space-y-3 border-t border-gray-100 pt-4 dark:border-dark-800">
          <div>
            <label class="input-label">Webhook</label>
            <input v-model.trim="channels.dingtalk.webhook" class="input" placeholder="https://oapi.dingtalk.com/robot/send?access_token=..." />
          </div>
          <div>
            <label class="input-label">{{ t('settings.signSecret') }}</label>
            <input v-model="dingtalkSecret" type="password" class="input"
              :placeholder="notify?.dingtalk.has_secret ? t('settings.secretKeep') : t('settings.secretOptional')" autocomplete="new-password" />
          </div>
        </div>
      </div>

      <!-- 飞书 -->
      <div class="card p-5">
        <div class="flex items-center justify-between gap-4">
          <div>
            <p class="font-medium text-gray-900 dark:text-white">{{ t('settings.feishu') }}</p>
            <p class="mt-0.5 text-xs text-gray-500 dark:text-dark-400">{{ t('settings.feishuDesc') }}</p>
          </div>
          <div class="flex items-center gap-3">
            <button class="btn btn-secondary text-xs" :disabled="testing === 'feishu'" @click="test('feishu')">
              {{ testing === 'feishu' ? t('common.loading') : t('settings.testSend') }}
            </button>
            <ToggleSwitch v-model="channels.feishu.enabled" />
          </div>
        </div>
        <div v-if="channels.feishu.enabled" class="mt-4 space-y-3 border-t border-gray-100 pt-4 dark:border-dark-800">
          <div>
            <label class="input-label">Webhook</label>
            <input v-model.trim="channels.feishu.webhook" class="input" placeholder="https://open.feishu.cn/open-apis/bot/v2/hook/..." />
          </div>
          <div>
            <label class="input-label">{{ t('settings.signSecret') }}</label>
            <input v-model="feishuSecret" type="password" class="input"
              :placeholder="notify?.feishu.has_secret ? t('settings.secretKeep') : t('settings.secretOptional')" autocomplete="new-password" />
          </div>
        </div>
      </div>

      <!-- Telegram -->
      <div class="card p-5">
        <div class="flex items-center justify-between gap-4">
          <div>
            <p class="font-medium text-gray-900 dark:text-white">Telegram</p>
            <p class="mt-0.5 text-xs text-gray-500 dark:text-dark-400">{{ t('settings.telegramDesc') }}</p>
          </div>
          <div class="flex items-center gap-3">
            <button class="btn btn-secondary text-xs" :disabled="testing === 'telegram'" @click="test('telegram')">
              {{ testing === 'telegram' ? t('common.loading') : t('settings.testSend') }}
            </button>
            <ToggleSwitch v-model="channels.telegram.enabled" />
          </div>
        </div>
        <div v-if="channels.telegram.enabled" class="mt-4 grid gap-3 border-t border-gray-100 pt-4 dark:border-dark-800 sm:grid-cols-2">
          <div>
            <label class="input-label">Bot Token</label>
            <input v-model="telegramToken" type="password" class="input"
              :placeholder="notify?.telegram.has_bot_token ? t('settings.secretKeep') : '123456:ABC-DEF...'" autocomplete="new-password" />
          </div>
          <div>
            <label class="input-label">Chat ID</label>
            <input v-model.trim="channels.telegram.chat_id" class="input" placeholder="-1001234567890" />
          </div>
        </div>
      </div>

      <!-- 邮件 -->
      <div class="card p-5">
        <div class="flex items-center justify-between gap-4">
          <div>
            <p class="font-medium text-gray-900 dark:text-white">{{ t('settings.email') }}</p>
            <p class="mt-0.5 text-xs text-gray-500 dark:text-dark-400">{{ t('settings.emailDesc') }}</p>
          </div>
          <div class="flex items-center gap-3">
            <button class="btn btn-secondary text-xs" :disabled="testing === 'email'" @click="test('email')">
              {{ testing === 'email' ? t('common.loading') : t('settings.testSend') }}
            </button>
            <ToggleSwitch v-model="channels.email.enabled" />
          </div>
        </div>
        <div v-if="channels.email.enabled" class="mt-4 grid gap-3 border-t border-gray-100 pt-4 dark:border-dark-800 sm:grid-cols-2">
          <div>
            <label class="input-label">{{ t('settings.emailHost') }}</label>
            <input v-model.trim="channels.email.host" class="input" placeholder="smtp.example.com" />
          </div>
          <div class="grid grid-cols-2 gap-3">
            <div>
              <label class="input-label">{{ t('settings.emailPort') }}</label>
              <input v-model.number="channels.email.port" type="number" min="0" class="input" placeholder="465" />
            </div>
            <div>
              <label class="input-label">{{ t('settings.emailSecurity') }}</label>
              <select v-model="channels.email.security" class="input">
                <option value="ssl">{{ t('settings.emailSecuritySSL') }}</option>
                <option value="starttls">{{ t('settings.emailSecurityStartTLS') }}</option>
                <option value="none">{{ t('settings.emailSecurityNone') }}</option>
              </select>
            </div>
          </div>
          <div>
            <label class="input-label">{{ t('settings.emailUsername') }}</label>
            <input v-model.trim="channels.email.username" class="input" autocomplete="off" />
          </div>
          <div>
            <label class="input-label">{{ t('settings.emailPassword') }}</label>
            <input v-model="emailPassword" type="password" class="input"
              :placeholder="notify?.email.has_password ? t('settings.secretKeep') : ''" autocomplete="new-password" />
          </div>
          <div>
            <label class="input-label">{{ t('settings.emailFrom') }}</label>
            <input v-model.trim="channels.email.from" class="input" placeholder="SupeAi 监控 <noreply@example.com>" />
          </div>
          <div>
            <label class="input-label">{{ t('settings.emailTo') }}</label>
            <textarea v-model="emailToText" rows="3" class="input resize-none font-mono !text-xs" placeholder="ops@example.com"></textarea>
            <p class="mt-1 text-xs text-gray-400">{{ t('settings.emailToHint') }}</p>
          </div>
        </div>
      </div>
    </template>

    <!-- ===== 渠道推送 ===== -->
    <!-- 数据自持在面板里，父级只在保存按钮处按 activeTab 调一次 save() -->
    <StatusPushPanel v-else-if="activeTab === 'statusPush'" ref="statusPushRef" />
  </div>
</template>

<script setup lang="ts">
import { ref, computed, nextTick, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { settingsApi } from '@/api'
import { errorMessage } from '@/api/client'
import { useAppStore } from '@/stores/app'
import type { EmailChannelConfig, NotifyChannels, StrategySettings } from '@/types'
import Icon from '@/components/icons/Icon.vue'
import LoadingState from '@/components/common/LoadingState.vue'
import ToggleSwitch from '@/components/common/ToggleSwitch.vue'
import NotifyChannelPicker from '@/components/common/NotifyChannelPicker.vue'
import StatusPushPanel from '@/components/settings/StatusPushPanel.vue'
import SelfConnectionPanel from '@/components/settings/SelfConnectionPanel.vue'

const { t } = useI18n()
const app = useAppStore()

const tabs = [
  { key: 'strategy', label: 'settings.tabStrategy', icon: 'clock' },
  { key: 'notify', label: 'settings.tabNotify', icon: 'chat' },
  { key: 'statusPush', label: 'settings.statusPush.tab', icon: 'chart' }
] as const

const activeTab = ref<(typeof tabs)[number]['key']>('strategy')
const loading = ref(true)
const saving = ref(false)
const testing = ref('')

// 子面板暴露 save()/reload()；只在渠道推送 tab 下渲染，因此切到该 tab 才会拉它的数据
const statusPushRef = ref<InstanceType<typeof StatusPushPanel>>()

// 策略
const strategy = ref<StrategySettings>({
  refresh_enabled: false,
  refresh_interval_seconds: 600,
  balance_alert_enabled: false,
  default_balance_threshold: 10,
  balance_notify_channels: [],
  balance_template: '',
  rate_alert_enabled: false,
  rate_notify_channels: [],
  rate_template: '',
  credit_alert_enabled: false,
  credit_notify_channels: [],
  credit_template: '',
  user_balance_alert_enabled: false,
  default_user_balance_threshold: 10,
  user_balance_notify_channels: [],
  user_balance_template: '',
  balance_remind_hours: 24,
  reconcile_enabled: true,
  reconcile_tolerance_cny: 5,
  reconcile_interval_hours: 3,
  console_url: ''
})

// 后端下发的默认模板与可用渠道（默认模板只在后端定义一份，避免前后端漂移）
const defaultBalanceTemplate = ref('')
const defaultRateTemplate = ref('')
const defaultCreditTemplate = ref('')
const defaultUserBalanceTemplate = ref('')
const availableChannels = ref<string[]>([])

const balanceVars = [
  { key: '{siteName}' },
  { key: '{balance}' },
  { key: '{threshold}' }
]
const rateVars = [
  { key: '{entityName}' },
  { key: '{oldRate}' },
  { key: '{newRate}' },
  { key: '{direction}' }
]
const creditVars = [
  { key: '{customerName}' },
  { key: '{band}' },
  { key: '{outstanding}' },
  { key: '{limit}' },
  { key: '{available}' }
]
const userBalanceVars = [
  { key: '{customerName}' },
  { key: '{userId}' },
  { key: '{balance}' },
  { key: '{threshold}' }
]

const balanceTemplateRef = ref<HTMLTextAreaElement | null>(null)
const rateTemplateRef = ref<HTMLTextAreaElement | null>(null)
const creditTemplateRef = ref<HTMLTextAreaElement | null>(null)
const userBalanceTemplateRef = ref<HTMLTextAreaElement | null>(null)

/**
 * 各类告警的模板字段与 textarea ref 集中在一张表里，加一种告警只需补一行。
 * 渠道多选已收敛到 NotifyChannelPicker，这里不再关心渠道字段。
 */
type AlertKind = 'balance' | 'rate' | 'credit' | 'userBalance'
const ALERT_FIELDS: Record<
  AlertKind,
  { template: 'balance_template' | 'rate_template' | 'credit_template' | 'user_balance_template'
    ref: typeof balanceTemplateRef }
> = {
  balance: { template: 'balance_template', ref: balanceTemplateRef },
  rate: { template: 'rate_template', ref: rateTemplateRef },
  credit: { template: 'credit_template', ref: creditTemplateRef },
  userBalance: { template: 'user_balance_template', ref: userBalanceTemplateRef }
}

// 在光标位置插入变量；无 ref 时退化为追加
function insertVar(kind: AlertKind, v: string): void {
  const { template: key, ref: elRef } = ALERT_FIELDS[kind]
  const el = elRef.value
  const cur = strategy.value[key] || ''
  if (!el) {
    strategy.value = { ...strategy.value, [key]: cur + v }
    return
  }
  const s = el.selectionStart ?? cur.length
  const e = el.selectionEnd ?? s
  strategy.value = { ...strategy.value, [key]: cur.slice(0, s) + v + cur.slice(e) }
  nextTick(() => {
    el.focus()
    el.setSelectionRange(s + v.length, s + v.length)
  })
}

// UI 用分钟展示，落库为秒
const refreshIntervalMinutes = computed({
  get: () => Math.max(1, Math.round(strategy.value.refresh_interval_seconds / 60)),
  set: (v: number) => {
    strategy.value = { ...strategy.value, refresh_interval_seconds: Math.max(60, Math.round(v) * 60) }
  }
})

// 通知渠道（表单态；secret 单独存，空串 = 未改动不回传）
const notify = ref<NotifyChannels | null>(null)
const emptyEmail = (): EmailChannelConfig => ({
  enabled: false, host: '', port: 465, security: 'ssl', username: '', from: '', to: []
})
const channels = ref({
  dingtalk: { enabled: false, webhook: '' },
  feishu: { enabled: false, webhook: '' },
  telegram: { enabled: false, chat_id: '' },
  email: emptyEmail()
})
const dingtalkSecret = ref('')
const feishuSecret = ref('')
const telegramToken = ref('')
const emailPassword = ref('')
// 收件人用多行文本编辑，保存时才拆成数组：边输入边拆会把刚敲的换行吞掉
const emailToText = ref('')
function parseEmailTo(text: string): string[] {
  return text.split(/[\n,;]/).map((x) => x.trim()).filter(Boolean)
}

async function load(): Promise<void> {
  loading.value = true
  try {
    const [st, nf] = await Promise.all([settingsApi.getStrategy(), settingsApi.getNotify()])
    strategy.value = {
      ...st.strategy,
      balance_notify_channels: st.strategy.balance_notify_channels || [],
      rate_notify_channels: st.strategy.rate_notify_channels || [],
      credit_notify_channels: st.strategy.credit_notify_channels || [],
      user_balance_notify_channels: st.strategy.user_balance_notify_channels || [],
      default_user_balance_threshold: st.strategy.default_user_balance_threshold || 10,
      balance_remind_hours: st.strategy.balance_remind_hours ?? 24,
      reconcile_enabled: st.strategy.reconcile_enabled ?? true,
      reconcile_tolerance_cny: st.strategy.reconcile_tolerance_cny || 5,
      reconcile_interval_hours: st.strategy.reconcile_interval_hours || 3,
      console_url: st.strategy.console_url || ''
    }
    defaultBalanceTemplate.value = st.default_balance_template
    defaultRateTemplate.value = st.default_rate_template
    defaultCreditTemplate.value = st.default_credit_template
    defaultUserBalanceTemplate.value = st.default_user_balance_template
    availableChannels.value = st.available_channels || []
    notify.value = nf
    channels.value = {
      dingtalk: { enabled: nf.dingtalk.enabled, webhook: nf.dingtalk.webhook },
      feishu: { enabled: nf.feishu.enabled, webhook: nf.feishu.webhook },
      telegram: { enabled: nf.telegram.enabled, chat_id: nf.telegram.chat_id },
      email: nf.email
        ? {
            enabled: nf.email.enabled,
            host: nf.email.host,
            port: nf.email.port || 465,
            security: nf.email.security || 'ssl',
            username: nf.email.username,
            from: nf.email.from,
            to: nf.email.to || []
          }
        : emptyEmail()
    }
    emailToText.value = channels.value.email.to.join('\n')
  } catch (e) {
    app.showError(errorMessage(e))
  } finally {
    loading.value = false
  }
}

async function save(): Promise<void> {
  saving.value = true
  try {
    // 渠道推送的字段与策略/通知零重叠：只提交当前 tab，避免在别的 tab 点保存时
    // 用未加载的默认值覆盖远端配置（面板内部负责 PUT、覆盖本地值并重新加载）
    if (activeTab.value === 'statusPush') {
      const panel = statusPushRef.value
      if (!panel) return
      await panel.save()
      app.showSuccess(t('settings.saved'))
      return
    }
    await settingsApi.saveStrategy(strategy.value)
    await settingsApi.saveNotify({
      dingtalk: {
        ...channels.value.dingtalk,
        secret: dingtalkSecret.value ? dingtalkSecret.value : null
      },
      feishu: {
        ...channels.value.feishu,
        secret: feishuSecret.value ? feishuSecret.value : null
      },
      telegram: {
        enabled: channels.value.telegram.enabled,
        chat_id: channels.value.telegram.chat_id,
        bot_token: telegramToken.value ? telegramToken.value : null
      },
      email: {
        ...channels.value.email,
        to: parseEmailTo(emailToText.value),
        password: emailPassword.value ? emailPassword.value : null
      }
    })
    app.showSuccess(t('settings.saved'))
    dingtalkSecret.value = ''
    feishuSecret.value = ''
    telegramToken.value = ''
    emailPassword.value = ''
    await load()
  } catch (e) {
    app.showError(errorMessage(e))
  } finally {
    saving.value = false
  }
}

// 测试发送用「已保存」的配置：有未保存改动时先提示保存
async function test(channel: string): Promise<void> {
  testing.value = channel
  try {
    const r = await settingsApi.testNotify(channel)
    if (r.ok) {
      app.showSuccess(t('settings.testOk'))
    } else {
      app.showError(t('settings.testFailed') + ': ' + (r.error || ''))
    }
  } catch (e) {
    app.showError(errorMessage(e))
  } finally {
    testing.value = ''
  }
}

onMounted(load)
</script>
