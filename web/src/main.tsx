import { createRoot } from 'react-dom/client'
import { App as AntApp, ConfigProvider } from 'antd'
import zhCN from 'antd/locale/zh_CN'
import dayjs from 'dayjs'
import 'dayjs/locale/zh-cn'
import 'antd/dist/reset.css'
import './style.css'
import App from './App'

dayjs.locale('zh-cn')
createRoot(document.getElementById('root')!).render(
  <ConfigProvider
    locale={zhCN}
    button={{ autoInsertSpace: false }}
    theme={{
      token: {
        colorPrimary: '#1d60d6',
        colorInfo: '#1d60d6',
        colorText: '#16283e',
        colorTextSecondary: '#63748b',
        colorBorder: '#d5dee7',
        colorBorderSecondary: '#e7edf2',
        colorBgLayout: '#f3f6f9',
        fontFamily: 'Inter, "Segoe UI", "PingFang SC", "Microsoft YaHei", sans-serif',
        borderRadius: 7,
        controlHeight: 35,
        fontSize: 14,
      },
      components: {
        Table: {
          headerBg: '#f7f9fb',
          headerColor: '#627487',
          fontSize: 13,
          cellPaddingBlockMD: 11,
          cellPaddingInlineMD: 16,
        },
        Button: { primaryShadow: 'none', defaultShadow: 'none' },
        Form: { itemMarginBottom: 16 },
      },
    }}
  >
    <AntApp message={{ maxCount: 1, duration: 1.5 }}>
      <App />
    </AntApp>
  </ConfigProvider>,
)
