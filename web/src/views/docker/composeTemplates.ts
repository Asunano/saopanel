// P10 T10: example compose fragments. They are text, not applications: saving
// one still goes through the agent's validateComposeFile, so a template cannot
// express a privileged or host-network configuration. The wording says
// "示例片段", never "official app".

export interface ComposeTemplate {
  id: string
  name: string
  description: string
  yaml: string
}

export const COMPOSE_TEMPLATES: ComposeTemplate[] = [
  {
    id: 'nginx',
    name: 'nginx 静态站点',
    description: '一个 nginx 服务，发布 8080，挂载项目目录下的 ./www（首次启动是空目录，需要自己放站点文件）。',
    yaml: `services:
  web:
    image: nginx:1.27-alpine
    ports:
      - "8080:80"
    volumes:
      - ./www:/usr/share/nginx/html:ro
    restart: unless-stopped
`,
  },
  {
    id: 'node',
    name: 'Node.js 服务',
    description: '一个 Node 运行时容器，带环境变量与重启策略。',
    yaml: `services:
  app:
    image: node:22-alpine
    command: ["node", "server.js"]
    working_dir: /app
    environment:
      NODE_ENV: production
      TZ: Asia/Shanghai
    ports:
      - "3000:3000"
    restart: unless-stopped
`,
  },
  {
    id: 'postgres',
    name: 'PostgreSQL',
    description: '带命名卷的 PostgreSQL，密码来自 .env。',
    yaml: `services:
  db:
    image: postgres:16-alpine
    environment:
      POSTGRES_DB: app
      POSTGRES_USER: app
      POSTGRES_PASSWORD: \${DB_PASSWORD}
    volumes:
      - db-data:/var/lib/postgresql/data
    restart: unless-stopped

volumes:
  db-data:
`,
  },
  {
    id: 'redis',
    name: 'Redis 缓存',
    description: '一个带持久化卷的 Redis。',
    yaml: `services:
  cache:
    image: redis:7-alpine
    command: ["redis-server", "--appendonly", "yes"]
    volumes:
      - cache-data:/data
    restart: unless-stopped

volumes:
  cache-data:
`,
  },
  {
    id: 'web-db',
    name: 'nginx + PostgreSQL',
    description: '两个服务的示例：一个 Web 入口和一个数据库。',
    yaml: `services:
  web:
    image: nginx:1.27-alpine
    ports:
      - "8080:80"
    restart: unless-stopped
  db:
    image: postgres:16-alpine
    environment:
      POSTGRES_DB: app
      POSTGRES_USER: app
      POSTGRES_PASSWORD: \${DB_PASSWORD}
    volumes:
      - db-data:/var/lib/postgresql/data
    restart: unless-stopped

volumes:
  db-data:
`,
  },
]
