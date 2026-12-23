from fastapi import APIRouter, Depends

from .deps import verify_token

router = APIRouter(
    prefix="/items",
    dependencies=[Depends(verify_token)],
)


@router.get("/")
async def list_items():
    return []


@router.get("/{item_id}")
async def read_item(item_id: str):
    return {"id": item_id}
