import { Alert, Button, Form, Input } from 'antd'
import { ArrowRight, KeyRound, UserRound } from 'lucide-react'
import { useState } from 'react'
import { api, errorText, type User } from './api'
import { required } from './ui'

export function Brand() {
  return (
    <div className="brand">
      <img src="/logo.svg" width="36" alt="" />
      <div>
        FRT Simulator<small>人脸识别终端模拟器</small>
      </div>
    </div>
  )
}

export function Password({ optional }: { optional?: boolean }) {
  return (
    <Form.Item
      label={optional ? '新密码（留空保持原密码）' : '密码'}
      name="password"
      rules={[
        {
          validator: async (_, value) => {
            if (optional && !value) return
            const size = new TextEncoder().encode(value || '').length
            if (size < 8 || size > 72) throw new Error('请输入 8 至 72 字节的密码')
          },
        },
      ]}
    >
      <Input.Password prefix={<KeyRound size={17} />} autoComplete="new-password" placeholder="8 至 72 字节" />
    </Form.Item>
  )
}

function Illustration() {
  return (
    <svg viewBox="0 0 480 300" fill="none" aria-hidden="true" className="illustration">
      <defs>
        <linearGradient id="screen" x2="1" y2="1">
          <stop stopColor="#205363" />
          <stop offset="1" stopColor="#10263f" />
        </linearGradient>
        <linearGradient id="scan">
          <stop stopColor="#42ffe0" stopOpacity="0" />
          <stop offset=".5" stopColor="#69ffe1" />
          <stop offset="1" stopColor="#42ffe0" stopOpacity="0" />
        </linearGradient>
      </defs>
      {[112, 144, 184].map((r) => (
        <circle key={r} cx="240" cy="150" r={r} stroke="#41888e" strokeDasharray="4 7" opacity=".5" />
      ))}
      {[
        [69, 86],
        [395, 68],
        [87, 231],
        [425, 202],
      ].map(([x, y]) => (
        <g key={x}>
          <path d={'M240 150 H' + (x + 240) / 2 + ' V' + y + ' H' + x} stroke="#398486" />
          <circle cx={x} cy={y} r="15" fill="#123346" stroke="#2a6e73" />
          <circle cx={x} cy={y} r="5" fill="#50decc" />
        </g>
      ))}
      <rect x="166" y="43" width="148" height="214" rx="22" fill="#0d2135" stroke="#74c5c5" strokeWidth="2" />
      <rect x="174" y="51" width="132" height="198" rx="16" fill="url(#screen)" />
      <circle cx="240" cy="68" r="5" stroke="#74c5c5" />
      <circle cx="240" cy="68" r="2" fill="#81f9e9" />
      <path d="M192 111v-13h13m70 0h13v13m0 65v13h-13m-70 0h-13v-13" stroke="#67e0c7" strokeWidth="2" />
      <path
        d="M240 111c15 0 21 12 21 26s-10 26-21 26-21-12-21-26 6-26 21-26Zm-32 70q32-29 64 0"
        stroke="#7bc6ce"
        strokeWidth="2"
      />
      <path d="m220 132 42 0-22 30-20-30 20-21 22 21-22 11-20-11m20-21v51" stroke="#72c6bc" opacity=".55" />
      <path d="M146 140h188" stroke="url(#scan)" strokeWidth="3" />
      <path d="M222 225h36" stroke="#50decc" strokeWidth="4" strokeLinecap="round" />
    </svg>
  )
}

export function Login({ setup, login }: { setup: boolean; login: (user: User) => void }) {
  const [error, fail] = useState('')
  const [busy, setBusy] = useState(false)
  async function submit(values: { username: string; password: string }) {
    setBusy(true)
    try {
      login(await api<User>(setup ? 'setup' : 'login', values))
    } catch (e) {
      fail(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <main className="login">
      <div className="login-card">
        <div className="cover">
          <Brand />
          <Illustration />
          <div>
            <h2>终端模拟与联调</h2>
            <p>管理设备集群，编排通行任务，实时跟踪协议消息。</p>
          </div>
        </div>
        <div className="login-form">
          <h1>{setup ? '创建管理员' : '登录控制台'}</h1>
          <p>{setup ? '首次使用，请设置管理员账号和密码。' : '使用管理员或操作员账号登录。'}</p>
          <Form layout="vertical" size="large" requiredMark={false} onFinish={submit}>
            <Form.Item label="用户名" name="username" rules={required}>
              <Input
                prefix={<UserRound size={17} />}
                autoComplete="username"
                placeholder="请输入用户名"
                autoFocus
              />
            </Form.Item>
            {setup ? (
              <Password />
            ) : (
              <Form.Item label="密码" name="password" rules={required}>
                <Input.Password
                  prefix={<KeyRound size={17} />}
                  autoComplete="current-password"
                  placeholder="请输入密码"
                />
              </Form.Item>
            )}
            {error && <Alert type="error" title={error} showIcon />}
            <Button block type="primary" loading={busy} htmlType="submit">
              {setup ? '创建并登录' : '登录'} <ArrowRight size={16} />
            </Button>
          </Form>
        </div>
      </div>
    </main>
  )
}
