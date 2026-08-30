import { useEffect, useMemo, useState } from 'react'
import { Layout, Menu, Tag, Space, Select, Typography } from 'antd'
import { BookOutlined,
  AppstoreOutlined,
  BlockOutlined,
  ClusterOutlined,
  FileTextOutlined,
  AuditOutlined,
  HomeOutlined,
  SettingOutlined,
  UserOutlined,
} from '@ant-design/icons'
import { Routes, Route, useNavigate, useLocation, Link } from 'react-router-dom'
import CatalogPage from './pages/CatalogPage'
import LayerCatalogPage from './pages/LayerCatalogPage'
import ModulesPage from './pages/ModulesPage'
import RequestsPage from './pages/RequestsPage'
import ApprovalPage from './pages/ApprovalPage'
import RequestDetailPage from './pages/RequestDetailPage'
import AdminPage from './pages/AdminPage'
import ManualPage from './pages/ManualPage'
import { listTeams, type Team } from './api'

const { Sider, Header, Content } = Layout

interface MenuItem {
  key: string
  label: string
  icon: React.ReactNode
  path: string
}

const menuItems: MenuItem[] = [
  { key: 'catalog', label: '资源目录', icon: <AppstoreOutlined />, path: '/catalog' },
  { key: 'layers', label: '资源清单', icon: <BlockOutlined />, path: '/layers' },
  { key: 'modules', label: '模块仓库', icon: <ClusterOutlined />, path: '/modules' },
  { key: 'requests', label: '我的工单', icon: <FileTextOutlined />, path: '/requests' },
  { key: 'approvals', label: '审批中心', icon: <AuditOutlined />, path: '/approvals' },
  { key: 'admin', label: '管理设置', icon: <SettingOutlined />, path: '/admin' },
  { key: 'manual', label: '使用手册', icon: <BookOutlined />, path: '/manual' },
]

const titleMap: Record<string, string> = {
  '/': '首页',
  '/catalog': '资源目录',
  '/layers': '资源清单',
  '/modules': '模块仓库',
  '/requests': '我的工单',
  '/approvals': '审批中心',
  '/admin': '管理设置',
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

  const selectedKey = useMemo(() => {
    const base = '/' + location.pathname.split('/')[1]
    return menuItems.find((m) => m.path === base)?.key ?? 'catalog'
  }, [location.pathname])

  const pageTitle = useMemo(() => {
    if (location.pathname.startsWith('/requests/')) return '工单详情'
    return titleMap[location.pathname] ?? 'Aether IaC 自助平台'
  }, [location.pathname])

  return (
    <Layout style={{ minHeight: '100vh' }}>
      <Sider collapsible width={220} style={{ background: '#001529' }}>
        <div style={{ height: 56, display: 'flex', alignItems: 'center', justifyContent: 'center', color: '#fff', fontSize: 18, fontWeight: 700 }}>
          🏗️ Aether
        </div>
        <Menu
          theme="dark"
          mode="inline"
          selectedKeys={[selectedKey]}
          onClick={({ key }) => {
            const item = menuItems.find((m) => m.key === key)
            if (item) navigate(item.path)
          }}
          items={[
            ...menuItems.map((m) => ({ key: m.key, icon: m.icon, label: m.label })),
            { key: 'home', icon: <HomeOutlined />, label: <Link to="/">首页</Link> },
          ]}
        />
      </Sider>
      <Layout>
        <Header style={{ background: '#fff', padding: '0 24px', display: 'flex', alignItems: 'center', justifyContent: 'space-between', borderBottom: '1px solid #f0f0f0' }}>
          <h2 style={{ margin: 0, fontSize: 18 }}>{pageTitle}</h2>
          <Space>
            {/* MVP identity selector — replaces full OIDC login for dev */}
            <UserOutlined />
            <Select
              showSearch
              style={{ width: 160 }}
              placeholder="选择身份"
              value={currentUser || undefined}
              onChange={handleUserChange}
              options={[
                { label: 'admin (平台运维)', value: 'admin' },
                { label: 'alice (订单团队)', value: 'alice' },
                { label: 'bob (DBA 团队)', value: 'bob' },
                { label: 'carol (中间件团队)', value: 'carol' },
              ]}
            />
            <Select
              showSearch
              style={{ width: 160 }}
              placeholder="所属团队"
              value={currentTeamId || undefined}
              onChange={handleTeamChange}
              options={teams.map((t) => ({ label: `${t.name} (${t.slug})`, value: t.id }))}
            />
            {currentUser ? <Tag color="blue">{currentUser}</Tag> : <Tag>未登录</Tag>}
            {currentTeam ? <Tag color="purple">{currentTeam.name}</Tag> : null}
          </Space>
        </Header>
        <Content style={{ margin: 24, padding: 24, background: '#fff', borderRadius: 8, minHeight: 360 }}>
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
        </Content>
      </Layout>
    </Layout>
  )
}
