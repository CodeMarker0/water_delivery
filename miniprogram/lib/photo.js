const remote = require('./remote')

const maxBytes = 5 * 1024 * 1024
function selectPhoto() {
  return new Promise((resolve, reject) => {
    const success = result => {
      const file = result.tempFiles && result.tempFiles[0]
      const path = file && (file.tempFilePath || file.path)
      if (!path) return reject(new Error('未能读取所选图片'))
      if (file.size > maxBytes && wx.compressImage) {
        wx.compressImage({
          src: path, quality: 75, compressedWidth: 1440,
          success: r => resolve(r.tempFilePath), fail: () => reject(new Error('请换一张不超过 5 MB 的图片'))
        })
      } else resolve(path)
    }
    const fail = error => /cancel/.test(error.errMsg || '') ? resolve('') : reject(new Error('无法选择图片，请检查相册或相机权限'))
    const options = { count: 1, sourceType: ['album', 'camera'], sizeType: ['compressed'], success, fail }
    if (wx.chooseMedia) wx.chooseMedia({ ...options, mediaType: ['image'] })
    else wx.chooseImage(options)
  })
}

async function uploadPhoto(path, storage, progress) {
  const data = await new Promise((resolve, reject) => wx.getFileSystemManager().readFile({
    filePath: path, success: res => resolve(res.data), fail: () => reject(new Error('读取图片失败，请重新选择'))
  }))
  if (!data || !data.byteLength || data.byteLength > maxBytes) throw new Error('图片不能超过 5 MB')
  const endpoint = '/staff/product-images'
  // Buffers from the WeChat native file bridge may belong to another JS
  // context. Specify the payload type explicitly instead of using instanceof.
  const upload = (url, bytes) => remote.fetchData(url, { method: 'POST', data: bytes, binary: true })
  const size = 20 * 1024
  let result
  if (storage === 'database' && data.byteLength > size) {
    const count = Math.ceil(data.byteLength / size)
    const url = endpoint + '?upload=' + remote.attemptKey() + '&count=' + count + '&part='
    let next = 0, done = 0
    const worker = async () => {
      while (next < count - 1) {
        const i = next++
        await upload(url + i, data.slice(i * size, (i + 1) * size))
        if (progress) progress(Math.floor(++done * 100 / count))
      }
    }
    await Promise.all([worker(), worker(), worker(), worker()])
    result = await upload(url + (count - 1), data.slice((count - 1) * size))
  } else result = await upload(endpoint, data)
  if (!/^[a-f0-9]{64}$/.test(result.imageKey || '')) throw new Error('图片保存失败，请重试')
  return result.imageKey
}

module.exports = { selectPhoto, uploadPhoto }
