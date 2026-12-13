import { ExternalLink, Image as ImageIcon } from 'lucide-react'
import { useQuery } from '@tanstack/react-query'
import { apiFetch } from '../api/client'
import { ErrorNotice, EmptyState, Loading } from './Feedback'
import { Modal } from './Modal'

type Props = {
  requestID: string
  expectedCount: number
  onClose: () => void
}

export function RequestImagesModal({ requestID, expectedCount, onClose }: Props) {
  const images = useQuery({
    queryKey: ['request-images', requestID],
    queryFn: () => apiFetch<{ items: string[] }>(`/api/usage/${requestID}/images`),
    staleTime: 60_000,
  })

  return (
    <Modal wide title="图片结果" description={`这次请求记录了 ${expectedCount} 张图片；图片地址来自已发布的图片空间。`} onClose={onClose}>
      {images.isPending ? <Loading label="正在加载图片" /> : images.isError ? <ErrorNotice message="无法加载图片结果，请稍后重试" /> : images.data.items.length === 0 ? (
        <EmptyState title="暂时没有可预览的图片" description="这条记录可能是旧请求，或当时没有发布图片地址。可以在调用日志中核对请求详情。" />
      ) : (
        <div className="request-image-grid">
          {images.data.items.map((url, index) => (
            <figure className="request-image-card" key={url}>
              <a href={url} target="_blank" rel="noopener noreferrer" aria-label={`打开第 ${index + 1} 张图片原图`}>
                <img src={url} alt={`第 ${index + 1} 张生成图片`} loading="lazy" />
              </a>
              <figcaption>
                <span><ImageIcon size={15} /> 图片 {index + 1}</span>
                <a href={url} target="_blank" rel="noopener noreferrer">打开原图 <ExternalLink size={14} /></a>
              </figcaption>
            </figure>
          ))}
        </div>
      )}
    </Modal>
  )
}
