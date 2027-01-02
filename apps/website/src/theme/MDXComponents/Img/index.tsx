import React, { useCallback, useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import clsx from 'clsx'
import type { Props } from '@theme/MDXComponents/Img'

import styles from './styles.module.css'

const MIN_SCALE = 1
const MAX_SCALE = 3
const SCALE_STEP = 0.5

function clampScale(value: number): number {
  return Math.min(MAX_SCALE, Math.max(MIN_SCALE, Math.round(value * 100) / 100))
}

export default function MDXImg(props: Props): React.ReactElement {
  const { className, alt, src, title, ...rest } = props
  const [open, setOpen] = useState(false)
  const [scale, setScale] = useState(1)
  const [offset, setOffset] = useState({ x: 0, y: 0 })
  const [dragging, setDragging] = useState(false)

  const triggerRef = useRef<HTMLButtonElement>(null)
  const closeButtonRef = useRef<HTMLButtonElement>(null)
  const dragRef = useRef<{
    active: boolean
    moved: boolean
    startX: number
    startY: number
    originX: number
    originY: number
  }>({ active: false, moved: false, startX: 0, startY: 0, originX: 0, originY: 0 })

  const close = useCallback(() => {
    setOpen(false)
    setScale(1)
    setOffset({ x: 0, y: 0 })
    setDragging(false)
    requestAnimationFrame(() => triggerRef.current?.focus())
  }, [])

  const resetZoom = useCallback(() => {
    setScale(1)
    setOffset({ x: 0, y: 0 })
  }, [])

  const zoomBy = useCallback((delta: number) => {
    setScale((prev) => {
      const next = clampScale(prev + delta)
      if (next === 1) {
        setOffset({ x: 0, y: 0 })
      }
      return next
    })
  }, [])

  useEffect(() => {
    if (!open) return

    const previousOverflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    closeButtonRef.current?.focus()

    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault()
        close()
      } else if (event.key === '+' || event.key === '=') {
        event.preventDefault()
        zoomBy(SCALE_STEP)
      } else if (event.key === '-') {
        event.preventDefault()
        zoomBy(-SCALE_STEP)
      } else if (event.key === '0') {
        event.preventDefault()
        resetZoom()
      }
    }

    window.addEventListener('keydown', onKeyDown)
    return () => {
      document.body.style.overflow = previousOverflow
      window.removeEventListener('keydown', onKeyDown)
    }
  }, [open, close, zoomBy, resetZoom])

  const onWheel = useCallback((event: React.WheelEvent<HTMLDivElement>) => {
    if (!event.ctrlKey && !event.metaKey) return
    event.preventDefault()
    zoomBy(event.deltaY < 0 ? 0.25 : -0.25)
  }, [zoomBy])

  const onPointerDown = (event: React.PointerEvent<HTMLImageElement>) => {
    if (scale <= 1 || event.button !== 0) return
    event.preventDefault()
    event.currentTarget.setPointerCapture(event.pointerId)
    dragRef.current = {
      active: true,
      moved: false,
      startX: event.clientX,
      startY: event.clientY,
      originX: offset.x,
      originY: offset.y,
    }
    setDragging(true)
  }

  const onPointerMove = (event: React.PointerEvent<HTMLImageElement>) => {
    if (!dragRef.current.active) return
    const dx = event.clientX - dragRef.current.startX
    const dy = event.clientY - dragRef.current.startY
    if (Math.abs(dx) > 3 || Math.abs(dy) > 3) {
      dragRef.current.moved = true
    }
    setOffset({ x: dragRef.current.originX + dx, y: dragRef.current.originY + dy })
  }

  const onPointerUp = (event: React.PointerEvent<HTMLImageElement>) => {
    if (!dragRef.current.active) return
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId)
    }
    dragRef.current.active = false
    setDragging(false)
  }

  const onExpandedImageClick = (event: React.MouseEvent<HTMLImageElement>) => {
    event.stopPropagation()
    if (dragRef.current.moved) {
      dragRef.current.moved = false
      return
    }
    if (scale > 1) {
      resetZoom()
    } else {
      setScale(1.75)
    }
  }

  if (!src) {
    return (
      <img
        decoding="async"
        loading="lazy"
        {...props}
        className={clsx(className, styles.img)}
      />
    )
  }

  const label = alt ? `Expand image: ${alt}` : 'Expand image'

  return (
    <>
      <button
        ref={triggerRef}
        type="button"
        className={styles.trigger}
        onClick={() => setOpen(true)}
        aria-label={label}
        title={title ?? 'Click to expand'}
      >
        <img
          decoding="async"
          loading="lazy"
          src={src}
          alt={alt}
          title={title}
          {...rest}
          className={clsx(className, styles.img)}
        />
        <span className={styles.hint} aria-hidden="true">
          Expand
        </span>
      </button>

      {open &&
        typeof document !== 'undefined' &&
        createPortal(
          <div
            className={styles.overlay}
            role="dialog"
            aria-modal="true"
            aria-label={alt || 'Expanded image'}
            onClick={close}
            onWheel={onWheel}
          >
            <div className={styles.toolbar} onClick={(e) => e.stopPropagation()}>
              <span className={styles.caption}>{alt || ''}</span>
              <div className={styles.controls}>
                <button
                  type="button"
                  className={styles.controlButton}
                  onClick={() => zoomBy(-SCALE_STEP)}
                  disabled={scale <= MIN_SCALE}
                  aria-label="Zoom out"
                >
                  −
                </button>
                <button
                  type="button"
                  className={styles.controlButton}
                  onClick={resetZoom}
                  aria-label="Reset zoom"
                >
                  {Math.round(scale * 100)}%
                </button>
                <button
                  type="button"
                  className={styles.controlButton}
                  onClick={() => zoomBy(SCALE_STEP)}
                  disabled={scale >= MAX_SCALE}
                  aria-label="Zoom in"
                >
                  +
                </button>
                <a
                  href={src}
                  target="_blank"
                  rel="noopener noreferrer"
                  className={styles.controlButton}
                  aria-label="Open original image in new tab"
                  title="Open original"
                >
                  ↗
                </a>
                <button
                  ref={closeButtonRef}
                  type="button"
                  className={styles.controlButton}
                  onClick={close}
                  aria-label="Close expanded image"
                >
                  ×
                </button>
              </div>
            </div>

            <div className={styles.stage} onClick={close}>
              <img
                src={src}
                alt={alt}
                draggable={false}
                className={clsx(
                  styles.expandedImg,
                  scale > 1 && styles.zoomed,
                  dragging && styles.dragging,
                )}
                style={{
                  transform: `translate3d(${offset.x}px, ${offset.y}px, 0) scale(${scale})`,
                }}
                onClick={onExpandedImageClick}
                onPointerDown={onPointerDown}
                onPointerMove={onPointerMove}
                onPointerUp={onPointerUp}
                onPointerCancel={onPointerUp}
              />
            </div>
          </div>,
          document.body,
        )}
    </>
  )
}
