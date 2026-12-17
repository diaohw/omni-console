import { http } from "./client";

export async function listMongoDatabases(id: string): Promise<string[]> {
  const { data } = await http.get<string[]>(`/mongo/${id}/databases`);
  return data;
}

export async function listMongoCollections(id: string, db: string): Promise<string[]> {
  const { data } = await http.get<string[]>(`/mongo/${id}/collections`, {
    params: { db },
  });
  return data;
}

export type MongoSort = { field: string; dir: 1 | -1 };

export async function findDocuments(
  id: string,
  database: string,
  collection: string,
  filter: string,
  limit = 100,
  skip = 0,
  sort?: MongoSort | null
): Promise<Record<string, unknown>[]> {
  const { data } = await http.post<Record<string, unknown>[]>(`/mongo/${id}/find`, {
    database,
    collection,
    filter,
    limit,
    skip,
    sortField: sort?.field ?? "",
    sortDir: sort?.dir ?? 0,
  });
  return data;
}

/** 命中条数：分页要显示总条数/末页，必须由服务端数，不能按当前页推断 */
export async function countDocuments(
  id: string,
  database: string,
  collection: string,
  filter: string
): Promise<number> {
  const { data } = await http.post<{ count: number }>(`/mongo/${id}/count`, {
    database,
    collection,
    filter,
  });
  return data.count ?? 0;
}

export async function insertDocument(
  id: string,
  database: string,
  collection: string,
  doc: string
): Promise<void> {
  await http.post(`/mongo/${id}/insert`, { database, collection, doc });
}

export async function updateDocument(
  id: string,
  database: string,
  collection: string,
  filter: string,
  update: string
): Promise<void> {
  await http.post(`/mongo/${id}/update`, { database, collection, filter, update });
}

export async function deleteDocument(
  id: string,
  database: string,
  collection: string,
  filter: string
): Promise<void> {
  await http.post(`/mongo/${id}/delete`, { database, collection, filter });
}
