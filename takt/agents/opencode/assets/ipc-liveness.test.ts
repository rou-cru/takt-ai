import {expect,test} from "bun:test"
import {ipcOutput} from "./takt-vfs"

test("VFS drains stderr alongside stdout without backpressure",async()=>{
  const proc=Bun.spawn(["/bin/sh","-c","i=0; while [ $i -lt 4096 ]; do printf 'xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx' >&2; i=$((i+1)); done; printf result"],{stdout:"pipe",stderr:"pipe"})
  const [out,err,code]=await ipcOutput(proc,"test pipe",2000)
  expect(code).toBe(0);expect(out).toBe("result");expect(err).toHaveLength(262144)
})
test("VFS cancels an owned hung IPC process on its deadline",async()=>{
  const proc=Bun.spawn(["/bin/sh","-c","exec sleep 30"],{stdout:"pipe",stderr:"pipe"})
  await expect(ipcOutput(proc,"hung IPC",30)).rejects.toThrow("owned IPC process was cancelled")
  await proc.exited
  expect(proc.signalCode).toBe("SIGKILL")
})
