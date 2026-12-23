import { db } from "@/lib/db";

export async function DELETE(id: number) {
  await db.post.delete({ where: { id } });
}

export async function GET() {
  return await db.post.findMany();
}

export async function other(api: any) {
  return await db.widget.findMany();
}
