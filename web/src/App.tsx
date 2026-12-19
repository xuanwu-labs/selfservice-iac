// App shell (W19/W20 enterprise redesign): Ant Design Pro layout — dark
// sidebar, token-driven theme, PageContainer page headers (per page), and a
// single avatar dropdown carrying the MVP identity/team switcher (keeps the
// top bar to one control instead of three).
import { useEffect, useState } from 'react'
import { Card, ConfigProvider, Divider, Dropdown, Select, Space, Typography, theme as antdTheme } from 'antd'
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

const { Text } = Typography

const menuItems = [
  { path: '/catalog', name: '资源目录', icon: <AppstoreOutlined /> },
  { path: '/layers', name: '资源清单', icon: <BlockOutlined /> },
  { path: '/modules', name: '模块仓库', icon: <ClusterOutlined /> },
  { path: '/requests', name: '我的工单', icon: <FileTextOutlined /> },
  { path: '/approvals', name: '审批中心', icon: <AuditOutlined /> },
  { path: '/admin', name: '管理设置', icon: <SettingOutlined /> },
  { path: '/manual', name: '使用手册', icon: <BookOutlined /> },
]

const identityOptions = [
  { label: 'admin · 平台运维', value: 'admin' },
  { label: 'alice · 订单团队', value: 'alice' },
  { label: 'bob · DBA 团队', value: 'bob' },
  { label: 'carol · 中间件团队', value: 'carol' },
]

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

  return (
    <ConfigProvider
      locale={zhCN}
      theme={{
        token: {
          // Unified LIGHT enterprise theme (W21): one canvas family — white
          // chrome (header + sider) on a neutral layout background, indigo
          // accents, hairline borders. No mixed dark/light zones.
          colorPrimary: '#2f54eb',
          colorInfo: '#2f54eb',
          borderRadius: 8,
          colorBgLayout: '#f5f6f8',
          colorBorderSecondary: 'rgba(0,0,0,0.06)',
          fontSize: 14,
          fontFamily:
            "-apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', 'Helvetica Neue', Arial, sans-serif",
        },
        algorithm: antdTheme.defaultAlgorithm,
        components: {
          // Quieter table chrome: muted header labels on a near-white strip,
          // no header separator line — the Linear/TFC-style data-dense look.
          Table: {
            headerBg: '#fafbfc',
            headerColor: 'rgba(0,0,0,0.55)',
            headerSplitColor: 'transparent',
            cellPaddingBlock: 13,
          },
        },
      }}
    >
      <ProLayout
        title="Aether IaC"
        logo={<CloudServerOutlined style={{ fontSize: 24, color: '#2f54eb' }} />}
        layout="mix"
        fixSiderbar
        fixedHeader
        contentWidth="Fluid"
        contentStyle={{ paddingInline: 0, paddingBlock: 0 }}
        // route + location feed PageContainer's auto breadcrumb (per-page headers).
        location={{ pathname: location.pathname }}
        route={{ path: '/', routes: menuItems.map((m) => ({ path: m.path, name: m.name })) }}
        menu={{ request: async () => menuItems }}
        menuItemRender={(item, dom) => (
          <div onClick={() => item.path && navigate(item.path)}>{dom}</div>
        )}
        token={{
          sider: {
            colorMenuBackground: '#ffffff',
            colorTextMenu: 'rgba(0,0,0,0.62)',
            colorTextMenuSecondary: 'rgba(0,0,0,0.45)',
            colorTextMenuSelected: '#2f54eb',
            colorTextMenuActive: '#2f54eb',
            colorBgMenuItemSelected: '#eef2ff',
            colorBgMenuItemHover: 'rgba(0,0,0,0.03)',
            colorTextMenuItemHover: '#2f54eb',
            colorMenuItemDivider: 'rgba(0,0,0,0.06)',
          },
          header: {
            colorBgHeader: '#ffffff',
            colorHeaderTitle: '#111a2c',
            colorBgMenuItemHover: 'rgba(0,0,0,0.03)',
          },
        }}
        avatarProps={{
          icon: <UserOutlined />,
          title: currentUser || '未登录',
          render: (_props, dom) => (
            <Dropdown
              trigger={['click']}
              placement="bottomRight"
              dropdownRender={() => (
                <Card size="small" style={{ width: 300, boxShadow: '0 6px 24px rgba(0,0,0,0.12)' }}>
                  <Text type="secondary" style={{ fontSize: 12, display: 'block', marginBottom: 6 }}>
                    当前身份（MVP 演示账号）
                  </Text>
                  <Select
                    style={{ width: '100%' }}
                    placeholder="选择身份"
                    value={currentUser || undefined}
                    onChange={handleUserChange}
                    options={identityOptions}
                  />
                  <Divider style={{ margin: '12px 0' }} />
                  <Text type="secondary" style={{ fontSize: 12, display: 'block', marginBottom: 6 }}>
                    所属团队
                  </Text>
                  <Select
                    style={{ width: '100%' }}
                    placeholder="选择团队"
                    value={currentTeamId || undefined}
                    onChange={handleTeamChange}
                    options={teams.map((t) => ({ label: t.name, value: t.id }))}
                  />
                  <Divider style={{ margin: '12px 0' }} />
                  <Text type="secondary" style={{ fontSize: 12 }}>
                    身份与团队决定申请权限与目录可见范围；正式登录（OIDC）在 Phase 2 接入。
                  </Text>
                </Card>
              )}
            >
              {dom}
            </Dropdown>
          ),
        }}
        actionsRender={() => [
          <Space key="team" size={6}>
            {currentTeam ? (
              <Text style={{ fontSize: 13, color: 'rgba(0,0,0,0.65)' }}>{currentTeam.name}</Text>
            ) : (
              <Text style={{ fontSize: 13, color: 'rgba(0,0,0,0.35)' }}>未选择团队</Text>
            )}
          </Space>,
        ]}
      >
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
