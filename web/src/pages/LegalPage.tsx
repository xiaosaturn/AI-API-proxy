import { ArrowLeft, ImageIcon, ShieldCheck } from 'lucide-react'
import { Link } from 'react-router-dom'
import { contactEmail, operatorName, PublicFooter } from '../components/PublicFooter'
import { ThemeToggle } from '../components/ThemeProvider'

type LegalDocumentKind = 'terms' | 'privacy' | 'refund'

type LegalSection = {
  title: string
  paragraphs?: string[]
  items?: string[]
}

type LegalDocument = {
  title: string
  description: string
  sections: LegalSection[]
}

const effectiveDate = '2026 年 8 月 21 日'

const documents: Record<LegalDocumentKind, LegalDocument> = {
  terms: {
    title: '服务条款',
    description: '使用 Relay 前，请阅读本条款并了解账户、计费与内容使用规则。',
    sections: [
      {
        title: '一、服务运营者与适用范围',
        paragraphs: [
          `本服务由个人运营者运营。Relay 提供 AI API 接入、账号与密钥管理、人工额度、用量结算以及在线图片生成等数字化服务。`,
          '注册、登录、调用 API、使用一次性图片 Key 或继续使用本服务，表示你已阅读并同意本条款及相关政策。',
        ],
      },
      {
        title: '二、账户与密钥',
        items: [
          '你应妥善保存账户密码和 Relay API Key，不得公开分享、转售普通账户密钥或绕过平台限制。',
          '一次性图片 Key 仅用于订单约定的模型、数量、尺寸、质量和格式；成功生成并交付后即失效。',
          '因你主动泄露密钥、在不可信设备使用密钥或违反订单说明造成的损失，由你自行承担。',
        ],
      },
      {
        title: '三、计费与使用规则',
        paragraphs: [
          'AI 超市商品按提交订单时显示的人民币金额收款，不扣 API 余额。请核对收款人及金额后通过微信支付，并提交付款说明。商家核实到账后开始制作。遇到金额不符、重复付款或无法交付等问题，请保留订单号与支付记录并联系商家处理。',
          '普通 API 服务按照页面展示或双方约定的模型价格、实际或按官方公式估算的 Token 用量、图片规格、图片数量及计费倍率结算。一次性图片 Key 按创建时冻结的订单规格与价格执行。',
          '明确失败且未完成交付的请求不会消耗一次性 Key，可在服务恢复后重试；结果不确定的请求会暂停 Key，待人工核对后决定允许重试或确认完成。',
        ],
      },
      {
        title: '四、内容与禁止行为',
        items: [
          '你应在遵守适用法律法规、第三方权利和上游服务规则的前提下使用本服务。',
          '不得利用本服务生成、传播或处理违反适用法律法规、侵犯他人权益或具有欺诈、攻击、绕过安全限制性质的内容。',
          '你应确保提交的提示词、图片、文件及其他内容具有合法来源和必要授权。',
          '不得干扰平台运行、恶意并发请求、探测系统漏洞、转售未经授权的服务或使用自动化方式规避计费与风控。',
        ],
      },
      {
        title: '五、第三方服务与可用性',
        paragraphs: [
          'Relay 依赖 OpenAI 或其他兼容上游、网络服务商及基础设施提供商。模型能力、生成结果、处理时间和可用性可能受第三方影响。',
          '我们会尽力保障服务稳定，但不承诺服务永久无中断、生成结果完全符合预期或特定模型始终可用。计划维护或突发故障时，我们会在合理范围内处理和恢复。',
        ],
      },
      {
        title: '六、客户责任与后果承担',
        paragraphs: [
          '客户应自行判断提示词、上传内容、生成结果以及具体使用场景是否合法、合规并符合本条款。客户对其账户、Key、提交内容、生成结果和后续使用行为承担全部责任。',
          '因客户提交、生成、保存、传播或使用相关内容，或因客户违反法律法规、第三方权利及上游规则而产生的投诉、争议、索赔、行政处罚、损失或其他后果，均由客户自行处理并依法承担；因此给运营者或第三方造成损失的，客户应依法承担相应责任。',
          '运营者无法控制客户取得生成结果后的使用行为。法律明确规定不得免除或限制的运营者责任，不因本条款而免除或限制。',
        ],
      },
      {
        title: '七、知识产权与生成结果',
        paragraphs: [
          '网站程序、界面、标识和平台资料的相关权利归运营者或合法权利人所有。你对生成结果的使用还应遵守适用法律、上游服务规则以及第三方权利限制。',
          '你不得将生成结果用于冒充、侵权或其他违法用途。',
        ],
      },
      {
        title: '八、暂停、终止与责任限制',
        paragraphs: [
          '出现安全风险、欠费、违法违规、滥用或其他可能损害平台及第三方权益的情形时，我们可以限制、暂停或终止相关账户和密钥。',
          '在法律允许范围内，对于第三方服务中断、网络故障、不可抗力或用户不当使用造成的间接损失，我们不承担超出已支付相关服务费用范围的责任；法律另有强制规定的除外。',
        ],
      },
      {
        title: '九、条款更新与联系',
        paragraphs: [
          `我们可能根据服务变化更新本条款，并在本页面公布生效日期。如有问题，请联系 ${contactEmail}。`,
        ],
      },
    ],
  },
  privacy: {
    title: '隐私政策',
    description: '本政策说明小土星 AI 超市与 Relay 如何处理信息。',
    sections: [
      {
        title: '商城制作需求',
        paragraphs: ['下单后通过微信扫码支付，商家人工核实到账后，表单内容与参考图会发送给配置的 AI 服务商进行制作。单独填写的联系信息仅用于订单沟通。平台管理员可以查阅订单与成品。登录订单关联账号，游客凭专属链接取件，请勿转发。系统使用网络地址摘要限制重复提交，待付款订单通常保留 30 天，核款中及已收款未完成订单保留至问题处理完毕，成品交付满 30 天后定期清理订单和素材。付款说明仅供核对。平台另行保留订单号、核实金额、微信单号摘要及尾号、核款时间与操作人，用于对账和避免重复核销。需要提前删除时请联系平台核实。'],
      },
      {
        title: '一、我们处理的信息',
        items: [
          '账户信息：注册时提交的用户名、邮箱、密码哈希、邀请码使用记录和账户状态。',
          '服务与交易信息：订单标识、余额、价格、模型、接口路径、请求时间、Token 或图片用量、费用、请求状态和错误代码。',
          '安全信息：Relay Key 的摘要或加密数据、会话信息、IP 地址、请求标识、限流记录及必要的安全日志。',
          '生成内容：在线生图提示词和返回图片会在请求期间经过 Relay 与所选上游处理；Relay 应用数据库不主动保存提示词正文或生成图片正文。',
        ],
      },
      {
        title: '二、使用目的',
        items: [
          '完成注册登录、身份验证、密钥管理、API 转发、图片生成、计费结算和售后核对。',
          '防止密钥滥用、攻击、欺诈和异常请求，保障平台与用户安全。',
          '排查故障、审计额度变化、改进服务性能，并履行适用法律要求。',
        ],
      },
      {
        title: '三、上游与必要共享',
        paragraphs: [
          '为完成 AI 请求，你提交的提示词、图片或其他请求内容会发送给管理员选择的 OpenAI 官方或第三方兼容上游。上游将按照其自身条款和隐私规则处理相关内容。',
          '除完成服务、保障安全、遵守法律或获得你的授权外，我们不会主动出售你的个人信息。',
        ],
      },
      {
        title: '四、Key、Cookie 与本地存储',
        paragraphs: [
          '在线生图页输入的 Key 仅保留在当前页面内存中，不写入 localStorage 或 sessionStorage；成功生成后页面会清空 Key。后端仅使用已保存的摘要或加密材料完成鉴权。',
          '登录控制台使用必要 Cookie 维持会话和防止跨站请求伪造。这些 Cookie 仅用于提供核心功能。',
        ],
      },
      {
        title: '五、保存与安全',
        paragraphs: [
          '我们根据提供服务、结算、审计、安全和法定义务所需的期限保存必要信息，并采用访问控制、密码哈希、密钥摘要、加密存储和传输加密等措施。',
          '互联网服务无法保证绝对安全。发生可能影响你权益的安全事件时，我们会按照适用法律采取处置措施。',
        ],
      },
      {
        title: '六、你的权利',
        paragraphs: [
          `你可以通过 ${contactEmail} 申请查询、更正或删除依法可处理的个人信息，或咨询账户和隐私问题。为保护账户安全，我们可能要求验证身份。`,
        ],
      },
      {
        title: '七、未成年人',
        paragraphs: [
          '未成年人应在监护人指导和同意下使用本服务。请勿在提示词或上传内容中提交不必要的未成年人个人信息。',
        ],
      },
      {
        title: '八、政策更新',
        paragraphs: [
          '服务功能或信息处理方式发生变化时，我们会更新本政策并在本页面标注生效日期。法律另有强制规定的，依其规定执行。',
        ],
      },
    ],
  },
  refund: {
    title: '退款与售后说明',
    description: '本说明适用于 Relay 额度服务及一次性图片 Key 订单。',
    sections: [
      {
        title: '一、基本原则',
        paragraphs: [
          '我们根据数字化服务是否已经交付、Key 是否已经成功使用、故障责任及适用法律处理退款和售后。法律另有强制规定的，依其规定执行。',
        ],
      },
      {
        title: '二、一次性图片 Key',
        items: [
          '尚未成功使用且仍在有效期内：如订单规格有误或无法使用，请在继续尝试前联系售后核对。',
          '明确失败：系统不会消耗一次性 Key，客户可在故障排除后继续请求，通常无需退款。',
          '成功生成并返回约定数量的图片：视为数字化服务已经交付，一次性 Key 随即失效；除法律规定或交付内容与订单规格不符外，原则上不支持退款。',
          '结果不确定：Key 会进入人工核对状态。确认未完成交付后可恢复重试；确认已完成后将标记为已使用。',
        ],
      },
      {
        title: '三、普通 API 额度',
        paragraphs: [
          '普通 API 额度按照实际成功结算的 Token 或图片用量扣减。明确失败的预留额度会退回账户；处于待核对状态的请求需完成核对后结算或退回。',
          '已实际消耗的上游模型用量通常不支持撤销。账户剩余额度的其他退款安排以购买时约定和适用法律为准。',
        ],
      },
      {
        title: '四、申请售后',
        paragraphs: [
          `请发送邮件至 ${contactEmail}，提供订单号、购买时间、问题描述、错误截图以及 Key 的末四位。请勿在邮件中发送完整 Key 或账户密码。`,
          '我们会根据请求记录、上游状态和订单规格进行核验，并在核验完成后告知处理结果。',
        ],
      },
      {
        title: '五、不属于平台故障的情形',
        items: [
          '客户网络、设备、代理软件或第三方应用导致的请求失败。',
          '提示词违反法律、上游政策或模型安全限制而被拒绝。',
          '客户泄露、误用、并发使用 Key，或提交与订单规格不符的请求参数。',
          '生成结果属于模型正常随机性，主观风格偏好不一致但已按订单规格完成交付。',
        ],
      },
    ],
  },
}

export function LegalPage({ kind }: { kind: LegalDocumentKind }) {
  const document = documents[kind]

  return (
    <div className="legal-page">
      <header className="generator-header">
        <div className="legal-container generator-nav">
          <Link className="landing-brand" to="/" aria-label="Relay 首页"><span className="brand-mark"><ShieldCheck size={20} /></span><strong>Relay</strong></Link>
          <nav aria-label="协议页面导航">
            <Link to="/"><ArrowLeft size={15} /> 返回首页</Link>
            <Link to="/generate"><ImageIcon size={15} /> 在线生图</Link>
            <ThemeToggle compact />
          </nav>
        </div>
      </header>
      <main className="legal-container legal-main">
        <header className="legal-heading">
          <span>Relay 协议与政策</span>
          <h1>{document.title}</h1>
          <p>{document.description}</p>
          <small>生效日期：{kind === 'privacy' ? '2026 年 12 月 13 日' : effectiveDate}</small>
        </header>
        <div className="legal-layout">
          <article className="legal-document">
            {document.sections.map((section) => (
              <section key={section.title}>
                <h2>{section.title}</h2>
                {section.paragraphs?.map((paragraph) => <p key={paragraph}>{paragraph}</p>)}
                {section.items ? <ul>{section.items.map((item) => <li key={item}>{item}</li>)}</ul> : null}
              </section>
            ))}
          </article>
          <aside className="legal-aside">
            <strong>其他协议</strong>
            <Link className={kind === 'terms' ? 'active' : ''} to="/terms">服务条款</Link>
            <Link className={kind === 'privacy' ? 'active' : ''} to="/privacy">隐私政策</Link>
            <Link className={kind === 'refund' ? 'active' : ''} to="/refund-policy">退款与售后说明</Link>
            <div><span>运营方式</span><p>{operatorName}</p></div>
            <div><span>联系邮箱</span><a href={`mailto:${contactEmail}`}>{contactEmail}</a></div>
          </aside>
        </div>
      </main>
      <PublicFooter />
    </div>
  )
}
