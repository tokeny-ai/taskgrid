import React, { useState } from 'react';
import { KeyRound, X } from 'lucide-react';
import { Button, Input } from '@tokeny/ui';

export interface ByokDraft {
  providerName: string;
  baseUrl: string;
  modelName: string;
  apiKey: string;
  isEnabled: boolean;
}

const PRESETS: ReadonlyArray<{ label: string; providerName: string; baseUrl: string; modelName: string }> = [
  { label: 'DeepSeek', providerName: 'deepseek', baseUrl: 'https://api.deepseek.com/v1', modelName: 'deepseek-chat' },
  { label: '通义千问', providerName: 'qwen', baseUrl: 'https://dashscope.aliyuncs.com/compatible-mode/v1', modelName: 'qwen-plus' },
  { label: 'OpenAI', providerName: 'openai', baseUrl: 'https://api.openai.com/v1', modelName: 'gpt-4o-mini' },
  { label: '本地 Ollama', providerName: 'ollama', baseUrl: 'http://127.0.0.1:11434/v1', modelName: 'qwen2.5:14b' },
];

export interface CopilotSettingsProps {
  baseUrl: string;
  modelName: string;
  keyLast4: string;
  saving: boolean;
  pendingPrompt?: string;
  onSave: (draft: ByokDraft) => void;
  onClose?: () => void;
}

export const CopilotSettings: React.FC<CopilotSettingsProps> = ({
  baseUrl: initialBaseUrl,
  modelName: initialModel,
  keyLast4,
  saving,
  pendingPrompt,
  onSave,
  onClose,
}) => {
  const [providerName, setProviderName] = useState('openai-compatible');
  const [baseUrl, setBaseUrl] = useState(initialBaseUrl || 'https://api.deepseek.com/v1');
  const [modelName, setModelName] = useState(initialModel || 'deepseek-chat');
  const [apiKey, setApiKey] = useState('');

  const canSave = Boolean(baseUrl.trim() && modelName.trim() && (apiKey.trim() || keyLast4));

  return (
    <div
      data-testid="ai-byok-settings-card"
      className="space-y-3 rounded-xl border border-line-strong bg-subtle p-3"
    >
      <div className="flex items-center justify-between gap-2">
        <div className="flex items-center gap-1.5 text-[12.5px] font-semibold text-fg">
          <KeyRound className="h-3.5 w-3.5 text-brand" />
          <span>配置自带大模型 (BYOK)</span>
        </div>
        {onClose && (
          <button
            type="button"
            aria-label="关闭模型配置"
            onClick={onClose}
            className="flex h-6 w-6 items-center justify-center rounded-md text-fg-muted hover:bg-muted hover:text-fg cursor-pointer"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        )}
      </div>

      {pendingPrompt && (
        <div className="rounded-lg bg-brand-soft/60 px-2.5 py-1.5 text-[11px] text-brand">
          保存后将自动继续执行：「{pendingPrompt.slice(0, 32)}
          {pendingPrompt.length > 32 ? '…' : ''}」
        </div>
      )}

      <div className="flex flex-wrap gap-1">
        {PRESETS.map((p) => (
          <button
            key={p.label}
            type="button"
            onClick={() => {
              setProviderName(p.providerName);
              setBaseUrl(p.baseUrl);
              setModelName(p.modelName);
            }}
            className="rounded-md border border-line bg-surface px-2 py-0.5 text-[11px] font-medium text-fg-secondary hover:border-brand/50 hover:text-brand cursor-pointer"
          >
            {p.label}
          </button>
        ))}
      </div>

      <div className="space-y-2">
        <Input
          size="sm"
          label="OpenAI 兼容接口地址 (Base URL)"
          wrapperClassName="w-full"
          value={baseUrl}
          onChange={(e) => setBaseUrl(e.target.value)}
          placeholder="https://api.deepseek.com/v1"
        />
        <Input
          size="sm"
          label="模型名称 (Model)"
          wrapperClassName="w-full"
          value={modelName}
          onChange={(e) => setModelName(e.target.value)}
          placeholder="deepseek-chat / qwen-plus / gpt-4o"
        />
        <Input
          size="sm"
          type="password"
          label={keyLast4 ? `API Key（当前尾号 ****${keyLast4}，留空保留原密钥）` : 'API Key'}
          wrapperClassName="w-full"
          value={apiKey}
          onChange={(e) => setApiKey(e.target.value)}
          placeholder={keyLast4 ? '输入新 Key 覆盖，或留空' : 'sk-...'}
        />
      </div>

      <div className="flex items-center justify-end gap-1.5 pt-0.5">
        {onClose && (
          <Button size="sm" variant="ghost" onClick={onClose}>
            取消
          </Button>
        )}
        <Button
          size="sm"
          variant="primary"
          loading={saving}
          disabled={!canSave}
          onClick={() =>
            onSave({
              providerName,
              baseUrl: baseUrl.trim(),
              modelName: modelName.trim(),
              apiKey: apiKey.trim(),
              isEnabled: true,
            })
          }
        >
          保存并启用
        </Button>
      </div>
    </div>
  );
};
