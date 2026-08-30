// ManualPage: in-app operation manual (MVP acceptance guide). Mirrors
// docs/mvp-操作手册.md — keep the two in sync when the flow changes.
import { Card, Space, Steps, Typography, Alert } from 'antd'
import { PageContainer } from '@ant-design/pro-components'
import { Link } from 'react-router-dom'

const { Title, Paragraph, Text } = Typography

const steps = [
  { title: '管理设置', desc: '配置 Git 仓库 / 云账号 / State 后端与执行仓库（一次性）' },
  { title: '模块注册', desc: '注册原子模块并声明依赖（本模块变量 ← 上游输出）' },
  { title: '发布目录', desc: '注册后一键发布为服务目录项' },
  { title: '申请资源', desc: '目录页点申请，动态表单按模块契约渲染' },
  { title: '审批', desc: '审批中心批准 → 自动 apply（真实创建云资源）' },
  { title: '资源清单', desc: '已部署 Stack 按层展示' },
]

export default function ManualPage() {
  return (
    <PageContainer subTitle="MVP 验收操作指引">
      <Space direction="vertical" size="large" style={{ width: '100%' }}>
        <Alert
        type="info"
        showIcon
        message="本页为 MVP 验收操作指引；完整版手册见 docs/mvp-操作手册.md"
      />
      <Card size="small">
        <Title level={4}>端到端流程</Title>
        <Steps direction="vertical" size="small" current={-1}
          items={steps.map((s) => ({ title: s.title, description: s.desc }))} />
      </Card>

      <Card size="small" title="快速上手（当前环境已预配置）">
        <Paragraph>
          <Title level={5}>1. 申请一个 VPC</Title>
          到 <Link to="/">资源目录</Link> → VPC 行点 <Text strong>申请</Text> →
          选环境（dev）与团队 → 填 <Text code>vpc_cidr</Text>（如 172.21.0.0/16）与
          <Text code>vpc_name</Text> → 提交。约 15-30 秒后进入待审批。
        </Paragraph>
        <Paragraph>
          <Title level={5}>2. 审批并部署</Title>
          到 <Link to="/approvals">审批中心</Link> → 点 <Text strong>批准</Text> →
          自动执行 terraform apply（真实创建阿里云资源，约 20-60 秒）。
        </Paragraph>
        <Paragraph>
          <Title level={5}>3. 查看结果</Title>
          <Link to="/layers">资源清单</Link> 看已部署 Stack；
          <Link to="/requests">我的工单</Link> 看状态时间线；
          阿里云控制台可核对真实资源。
        </Paragraph>
        <Paragraph>
          <Title level={5}>4. 依赖链</Title>
          先完成 VPC，再申请 VSwitch（表单会提示自动选中上游 VPC）；
          ECS 需要 VSwitch + 安全组两个上游。
        </Paragraph>
      </Card>

      <Card size="small" title="常见问题">
        <Paragraph>
          <ul>
            <li>表单里没有 vpc_id？——注册时声明了依赖的变量由平台自动注入，不暴露给用户。</li>
            <li>红色告警"必须依赖尚未部署"？——先申请并完成上游资源。</li>
            <li>失败(可重试)？——进工单详情看阶段与错误尾部，可直接重试；多数为云侧（库存/余额）限制。</li>
            <li>已废弃的目录项不可申请。</li>
          </ul>
        </Paragraph>
      </Card>
      </Space>
    </PageContainer>
  )
}
