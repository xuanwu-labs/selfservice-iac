// App shell (W19 enterprise redesign): Ant Design Pro layout — dark sidebar,
// token-driven theme, page header with identity area. Same nav model as
// before; visual system upgraded to the Pro standard (the look behind
// Aliyun-style consoles).
import { useEffect, useMemo, useState } from 'react'
import { ConfigProvider, Select, Space, Tag, theme as antdTheme } from 'antd'
import { ProLayout } from '@ant-design/pro-components'
import {
  BookOutlined, AppstoreOutlined, BlockOutlined, ClusterOutlined,
  FileTextOutlined, AuditOutlined, SettingOutlined, UserOutlined,
  CloudServerOutlined,
} from '@ant-design/icons'
import zhCN from 'antd/locale/zh_CN'
import { Routes, Route, useNavigate, useLocation } from 'react-router-dom'
import CatalogPage from './pages/CatalogPage'
import LayerCatalogPage from './pages/LayerCatalogPage'
import ModulesPage from './pages/ModulesPage'
import RequestsPage from './pages/RequestsPage'
import ApprovalPage from './pages/ApprovalPage'
import RequestDetailPage from './pages/RequestDetailPage'
import AdminPage from './pages/AdminPage'
import ManualPage from './pages/ManualPage'
import { listTeams, type Team } from './api'

const menuItems = [
  { path: '/catalog', name: '资源目录', icon: <AppstoreOutlined /> },
  { path: '/layers', name: '资源清单', icon: <BlockOutlined /> },
  { path: '/modules', name: '模块仓库', icon: <ClusterOutlined /> },
  { path: '/requests', name: '我的工单', icon: <FileTextOutlined /> },
  { path: '/approvals', name: '审批中心', icon: <AuditOutlined /> },
  { path: '/admin', name: '管理设置', icon: <SettingOutlined /> },
  { path: '/manual', name: '使用手册', icon: <BookOutlined /> },
]

const titleMap: Record<string, string> = {
  '/': '资源目录',
  '/catalog': '资源目录',
  '/layers': '资源清单',
  '/modules': '模块仓库',
  '/requests': '我的工单',
  '/approvals': '审批中心',
  '/admin': '管理设置',
  '/manual': '使用手册',
}

export default function App() {
  const navigate = useNavigate()
  const location = useLocation()
  const [teams, setTeams] = useState<Team[]>([])
  // MVP identity: user + team stored in localStorage. Read on mount.
  const [currentUser, setCurrentUser] = useState(() => localStorage.getItem('aether_user') || '')
  const [currentTeamId, setCurrentTeamId] = useState(() => localStorage.getItem('aether_team_id') || '')

  useEffect(() => {
    listTeams().then(setTeams).catch(() => {})
  }, [])

  const currentTeam = teams.find((t) => t.id === currentTeamId)

  const handleUserChange = (user: string) => {
    setCurrentUser(user)
    localStorage.setItem('aether_user', user)
  }
  const handleTeamChange = (teamId: string) => {
    setCurrentTeamId(teamId)
    localStorage.setItem('aether_team_id', teamId)
  }

  const pageTitle = useMemo(() => {
    if (location.pathname.startsWith('/requests/')) return '工单详情'
    return titleMap[location.pathname] ?? 'Aether IaC 自助平台'
  }, [location.pathname])

  return (
    <ConfigProvider
      locale={zhCN}
      theme={{
        token: {
          // Enterprise token set: indigo primary (vs default blue), softer
          // radius, neutral canvas, compact type scale.
          colorPrimary: '#2f54eb',
          colorInfo: '#2f54eb',
          borderRadius: 8,
          colorBgLayout: '#f5f7fa',
          fontSize: 14,
        },
        algorithm: antdTheme.defaultAlgorithm,
      }}
    >
      <ProLayout
        title="Aether IaC"
        logo={<CloudServerOutlined style={{ fontSize: 26, color: '#fff' }} />}
        layout="mix"
        fixSiderbar
        contentStyle={{ paddingInline: 24, paddingBlock: 16 }}
        menu={{ request: async () => menuItems }}
        menuItemRender={(item, dom) => (
          <div onClick={() => item.path && navigate(item.path)}>{dom}</div>
        )}
        token={{
          sider: {
            colorMenuBackground: '#111a2c',
            colorTextMenu: 'rgba(255,255,255,0.68)',
            colorTextMenuSelected: '#fff',
            colorBgMenuItemSelected: 'rgba(47,84,235,0.55)',
            colorTextMenuItemHover: '#fff',
          },
          header: { colorBgHeader: 'rgba(255,255,255,0.92)', colorHeaderTitle: '#111a2c' },
        }}
        avatarProps={{
          icon: <UserOutlined />,
          title: currentUser || '未登录',
          render: (_props, dom) => dom,
        }}
        actionsRender={() => [
          <Space key="identity" size={8}>
            <Select
              size="small"
              showSearch={false}
              style={{ width: 140 }}
              placeholder="选择身份"
              value={currentUser || undefined}
              onChange={handleUserChange}
              options={[
                { label: 'admin · 平台运维', value: 'admin' },
                { label: 'alice · 订单团队', value: 'alice' },
                { label: 'bob · DBA 团队', value: 'bob' },
                { label: 'carol · 中间件团队', value: 'carol' },
              ]}
            />
            <Select
              size="small"
              showSearch={false}
              style={{ width: 150 }}
              placeholder="所属团队"
              value={currentTeamId || undefined}
              onChange={handleTeamChange}
              options={teams.map((t) => ({ label: t.name, value: t.id }))}
            />
            {currentTeam ? <Tag color="geekblue">{currentTeam.name}</Tag> : null}
          </Space>,
        ]}
      >
        <div style={{ marginBottom: 12, color: 'rgba(0,0,0,0.45)', fontSize: 13 }}>
          {pageTitle}
        </div>
        <Routes>
          <Route path="/" element={<CatalogPage />} />
          <Route path="/catalog" element={<CatalogPage />} />
          <Route path="/layers" element={<LayerCatalogPage />} />
          <Route path="/modules" element={<ModulesPage />} />
          <Route path="/requests" element={<RequestsPage />} />
          <Route path="/requests/:id" element={<RequestDetailPage />} />
          <Route path="/approvals" element={<ApprovalPage />} />
          <Route path="/admin" element={<AdminPage />} />
          <Route path="/manual" element={<ManualPage />} />
        </Routes>
      </ProLayout>
    </ConfigProvider>
  )
}
